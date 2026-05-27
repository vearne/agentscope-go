package memory

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/vearne/agentscope-go/internal/utils"
	"github.com/vearne/agentscope-go/pkg/message"
)

const (
	agentsMDFilename   = "AGENTS.md"
	agentsMDSystemID   = "agents-md-system"
	agentsMDSourceMeta = "AGENTS.md"
)

// MemoryCompressor compresses messages into long-term summary facts.
type MemoryCompressor interface {
	Compress(ctx context.Context, msgs []*message.Msg) ([]*message.Msg, error)
}

// LongTermLimit configures long-term retention and compaction triggers.
// Threshold uses understanding 1: compaction runs when count or bytes exceed Max*(1+Threshold),
// then removes the oldest Threshold fraction of entries.
type LongTermLimit struct {
	MaxEntries int
	MaxBytes   int64
	Threshold  float64
}

// MarkdownTieredMemory stores messages in markdown files with short-term (by day) and long-term tiers.
//
// Persistent agent instructions live in basePath/AGENTS.md (created empty if missing). Users may edit
// that file by hand; GetMemory, GetMessages, and ToStrList prepend its content as a system message on
// each read. AGENTS.md is not written by Add, is kept across Clear, and is not included in Size.
type MarkdownTieredMemory struct {
	basePath              string
	shortTermDays         int
	longTermLimit         LongTermLimit
	timezone              *time.Location
	compressor            MemoryCompressor
	asyncCompaction       bool
	maxSummaryFactsPerDay int

	meta *markdownMeta
	mu   sync.Mutex

	compactionRunning bool
}

// MarkdownTieredOption configures MarkdownTieredMemory.
type MarkdownTieredOption func(*MarkdownTieredMemory)

// WithMarkdownBasePath sets the root directory for markdown and meta files.
func WithMarkdownBasePath(path string) MarkdownTieredOption {
	return func(m *MarkdownTieredMemory) {
		m.basePath = path
	}
}

// WithShortTermDays sets how many calendar days of short-term files to retain.
func WithShortTermDays(days int) MarkdownTieredOption {
	return func(m *MarkdownTieredMemory) {
		m.shortTermDays = days
	}
}

// WithLongTermLimit sets long-term entry/byte limits and compaction threshold.
func WithLongTermLimit(limit LongTermLimit) MarkdownTieredOption {
	return func(m *MarkdownTieredMemory) {
		m.longTermLimit = limit
	}
}

// WithTimezone sets the timezone used for day boundaries. Defaults to time.Local.
func WithTimezone(loc *time.Location) MarkdownTieredOption {
	return func(m *MarkdownTieredMemory) {
		m.timezone = loc
	}
}

// WithCompressor sets the compressor used for promotion and compaction. Nil uses NoopCompressor.
func WithCompressor(c MemoryCompressor) MarkdownTieredOption {
	return func(m *MarkdownTieredMemory) {
		m.compressor = c
	}
}

// WithAsyncLongTermCompaction enables background long-term compaction (default true).
func WithAsyncLongTermCompaction(async bool) MarkdownTieredOption {
	return func(m *MarkdownTieredMemory) {
		m.asyncCompaction = async
	}
}

// WithMaxSummaryFactsPerDay limits summary facts produced per promotion/compaction batch.
func WithMaxSummaryFactsPerDay(n int) MarkdownTieredOption {
	return func(m *MarkdownTieredMemory) {
		m.maxSummaryFactsPerDay = n
	}
}

// NewMarkdownTieredMemory creates a markdown-backed tiered memory store and ensures basePath/AGENTS.md exists.
func NewMarkdownTieredMemory(opts ...MarkdownTieredOption) (*MarkdownTieredMemory, error) {
	m := &MarkdownTieredMemory{
		shortTermDays:         7,
		timezone:              time.Local,
		asyncCompaction:       true,
		maxSummaryFactsPerDay: 10,
		longTermLimit: LongTermLimit{
			MaxEntries: 500,
			MaxBytes:   4 * 1024 * 1024,
			Threshold:  0.2,
		},
	}
	for _, opt := range opts {
		opt(m)
	}
	if m.basePath == "" {
		return nil, fmt.Errorf("markdown base path is required")
	}
	if m.shortTermDays <= 0 {
		return nil, fmt.Errorf("short term days must be positive")
	}
	if m.timezone == nil {
		m.timezone = time.Local
	}
	if m.compressor == nil {
		m.compressor = NewNoopCompressor(m.maxSummaryFactsPerDay)
	} else {
		m.compressor = &boundedCompressor{inner: m.compressor, max: m.maxSummaryFactsPerDay}
	}
	if err := os.MkdirAll(filepath.Join(m.basePath, "short-term"), 0o755); err != nil {
		return nil, fmt.Errorf("create short-term dir: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(m.basePath, "long-term"), 0o755); err != nil {
		return nil, fmt.Errorf("create long-term dir: %w", err)
	}
	if err := m.loadMeta(); err != nil {
		return nil, err
	}
	if err := m.ensureAgentsMD(); err != nil {
		return nil, fmt.Errorf("ensure AGENTS.md: %w", err)
	}
	if err := m.rebuildIndexAndStats(); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *MarkdownTieredMemory) agentsMDPath() string {
	return filepath.Join(m.basePath, agentsMDFilename)
}

// ensureAgentsMD creates an empty AGENTS.md when missing so users can edit it by hand.
func (m *MarkdownTieredMemory) ensureAgentsMD() error {
	path := m.agentsMDPath()
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	return os.WriteFile(path, nil, 0o644)
}

func (m *MarkdownTieredMemory) readAgentsMDLocked() (string, error) {
	data, err := os.ReadFile(m.agentsMDPath())
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

func (m *MarkdownTieredMemory) agentsSystemMessageLocked() (*message.Msg, error) {
	content, err := m.readAgentsMDLocked()
	if err != nil {
		return nil, err
	}
	if content == "" {
		return nil, nil
	}
	msg := message.NewMsg("system", content, "system")
	msg.ID = agentsMDSystemID
	if msg.Metadata == nil {
		msg.Metadata = make(map[string]any)
	}
	msg.Metadata["source"] = agentsMDSourceMeta
	return msg, nil
}

// prependAgentsMDLocked prepends AGENTS.md as a system message; not persisted and not included in Size.
func (m *MarkdownTieredMemory) prependAgentsMDLocked(msgs []*message.Msg) ([]*message.Msg, error) {
	sys, err := m.agentsSystemMessageLocked()
	if err != nil {
		return nil, err
	}
	if sys == nil {
		return msgs, nil
	}
	out := make([]*message.Msg, 0, len(msgs)+1)
	out = append(out, sys)
	out = append(out, msgs...)
	return out, nil
}

func (m *MarkdownTieredMemory) shortTermDir() string {
	return filepath.Join(m.basePath, "short-term")
}

func (m *MarkdownTieredMemory) longTermDir() string {
	return filepath.Join(m.basePath, "long-term")
}

func (m *MarkdownTieredMemory) todayDate() string {
	return time.Now().In(m.timezone).Format("2006-01-02")
}

func (m *MarkdownTieredMemory) shortTermFile(date string) string {
	return filepath.Join(m.shortTermDir(), date+".md")
}

func (m *MarkdownTieredMemory) relShortTermFile(date string) string {
	return filepath.ToSlash(filepath.Join("short-term", date+".md"))
}

func (m *MarkdownTieredMemory) relLongTermFile(name string) string {
	return filepath.ToSlash(filepath.Join("long-term", name))
}

// Add adds messages to today's short-term file.
func (m *MarkdownTieredMemory) Add(ctx context.Context, msgs ...*message.Msg) error {
	return m.AddWithMarks(ctx, msgs, nil)
}

// AddWithMarks adds messages with marks to today's short-term file.
func (m *MarkdownTieredMemory) AddWithMarks(ctx context.Context, msgs []*message.Msg, marks []string) error {
	if len(msgs) == 0 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	date := m.todayDate()
	if err := m.appendShortTermLocked(ctx, date, msgs, marks); err != nil {
		return err
	}
	if err := m.promoteExpiredShortTermLocked(ctx); err != nil {
		return err
	}
	m.maybeTriggerCompactionLocked(ctx)
	return nil
}

func (m *MarkdownTieredMemory) appendShortTermLocked(ctx context.Context, date string, msgs []*message.Msg, marks []string) error {
	_ = ctx
	path := m.shortTermFile(date)
	existing, existingMarks, err := m.readMarkdownFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	sections := make([]string, 0, len(existing)+len(msgs))
	for i, msg := range existing {
		sec, err := encodeMsgSection(msg, existingMarks[i], tierShortTerm, kindMessage, "", nil)
		if err != nil {
			return err
		}
		sections = append(sections, sec)
	}
	markList := marks
	if markList == nil {
		markList = []string{}
	}
	startSection := len(existing)
	for i, msg := range msgs {
		if msg.ID == "" {
			msg.ID = utils.ShortUUID()
		}
		sec, err := encodeMsgSection(msg, markList, tierShortTerm, kindMessage, "", nil)
		if err != nil {
			return err
		}
		sections = append(sections, sec)
		m.setIndexEntry(msg.ID, tierShortTerm, m.relShortTermFile(date), startSection+i)
	}
	content := joinMsgSections(sections)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write short-term file: %w", err)
	}
	return m.saveMeta()
}

func (m *MarkdownTieredMemory) readMarkdownFile(path string) ([]*message.Msg, [][]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	return decodeMsgSections(string(data))
}

func (m *MarkdownTieredMemory) promoteExpiredShortTermLocked(ctx context.Context) error {
	cutoff := time.Now().In(m.timezone).AddDate(0, 0, -m.shortTermDays)
	entries, err := os.ReadDir(m.shortTermDir())
	if err != nil {
		return fmt.Errorf("read short-term dir: %w", err)
	}
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".md") {
			continue
		}
		date := strings.TrimSuffix(ent.Name(), ".md")
		day, err := time.ParseInLocation("2006-01-02", date, m.timezone)
		if err != nil {
			continue
		}
		if !day.Before(cutoff) {
			continue
		}
		path := m.shortTermFile(date)
		msgs, _, err := m.readMarkdownFile(path)
		if err != nil {
			return fmt.Errorf("read short-term %s: %w", date, err)
		}
		if len(msgs) == 0 {
			if rmErr := os.Remove(path); rmErr != nil && !os.IsNotExist(rmErr) {
				return rmErr
			}
			continue
		}
		summaries, err := m.compressor.Compress(ctx, msgs)
		if err != nil {
			return fmt.Errorf("compress promotion %s: %w", date, err)
		}
		sourceIDs := make([]string, 0, len(msgs))
		for _, msg := range msgs {
			sourceIDs = append(sourceIDs, msg.ID)
			m.removeIndexEntries(msg.ID)
		}
		if err := m.writeLongTermSummariesLocked(date, summaries, sourceIDs); err != nil {
			return err
		}
		if err := os.Remove(path); err != nil {
			return fmt.Errorf("remove promoted short-term %s: %w", date, err)
		}
		m.meta.Stats.LastPromotionAt = time.Now().Format(time.RFC3339)
	}
	if err := m.rebuildIndexAndStats(); err != nil {
		return err
	}
	return m.saveMeta()
}

func (m *MarkdownTieredMemory) writeLongTermSummariesLocked(sourceDate string, summaries []*message.Msg, sourceIDs []string) error {
	if len(summaries) == 0 {
		return nil
	}
	rel := m.relLongTermFile(sourceDate + ".md")
	path := filepath.Join(m.basePath, rel)
	sections := make([]string, 0, len(summaries))
	for i, sum := range summaries {
		if sum.ID == "" {
			sum.ID = utils.ShortUUID()
		}
		if sum.Metadata == nil {
			sum.Metadata = make(map[string]any)
		}
		sum.Metadata["tier"] = tierLongTerm
		sum.Metadata["kind"] = kindSummary
		sum.Metadata["source_date"] = sourceDate
		sec, err := encodeMsgSection(sum, nil, tierLongTerm, kindSummary, sourceDate, sourceIDs)
		if err != nil {
			return err
		}
		sections = append(sections, sec)
		m.setIndexEntry(sum.ID, tierLongTerm, rel, i)
	}
	content := joinMsgSections(sections)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write long-term file: %w", err)
	}
	return nil
}

func (m *MarkdownTieredMemory) maybeTriggerCompactionLocked(ctx context.Context) {
	if !m.shouldCompactLocked() {
		return
	}
	if m.asyncCompaction {
		if m.compactionRunning {
			return
		}
		m.compactionRunning = true
		go func() {
			if err := m.runCompaction(context.Background()); err != nil {
				log.Printf("[MarkdownTieredMemory] compaction error: %v", err)
			}
			m.mu.Lock()
			m.compactionRunning = false
			m.mu.Unlock()
		}()
		return
	}
	if err := m.compactLongTermLocked(ctx); err != nil {
		log.Printf("[MarkdownTieredMemory] compaction error: %v", err)
	}
}

func (m *MarkdownTieredMemory) shouldCompactLocked() bool {
	lim := m.longTermLimit
	count := m.meta.Stats.LongTermEntryCount
	bytes := m.meta.Stats.LongTermBytes
	if lim.MaxEntries > 0 && float64(count) > float64(lim.MaxEntries)*(1+lim.Threshold) {
		return true
	}
	if lim.MaxBytes > 0 && float64(bytes) > float64(lim.MaxBytes)*(1+lim.Threshold) {
		return true
	}
	return false
}

func (m *MarkdownTieredMemory) runCompaction(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.compactLongTermLocked(ctx)
}

func (m *MarkdownTieredMemory) compactLongTermLocked(ctx context.Context) error {
	entries, err := m.collectLongTermEntriesLocked()
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return nil
	}
	lim := m.longTermLimit
	removeCount := m.compactionRemoveCount(int(m.meta.Stats.LongTermEntryCount), lim.MaxEntries, lim.Threshold)
	if lim.MaxBytes > 0 && m.meta.Stats.LongTermBytes > int64(float64(lim.MaxBytes)*(1+lim.Threshold)) {
		var acc int64
		byteRemove := 0
		target := int64(float64(m.meta.Stats.LongTermBytes) * lim.Threshold)
		for i, e := range entries {
			if acc >= target {
				break
			}
			acc += e.bytes
			byteRemove = i + 1
		}
		if byteRemove > removeCount {
			removeCount = byteRemove
		}
	}
	if removeCount <= 0 {
		return nil
	}
	if removeCount > len(entries) {
		removeCount = len(entries)
	}
	toMerge := entries[:removeCount]
	toKeep := entries[removeCount:]
	msgs := make([]*message.Msg, 0, len(toMerge))
	for _, e := range toMerge {
		msgs = append(msgs, e.msg)
		m.removeIndexEntries(e.msg.ID)
	}
	merged, err := m.compressor.Compress(ctx, msgs)
	if err != nil {
		return fmt.Errorf("compact compress: %w", err)
	}

	keepByFile := make(map[string][]longTermEntry)
	for _, e := range toKeep {
		keepByFile[e.relFile] = append(keepByFile[e.relFile], e)
	}
	touched := make(map[string]struct{})
	for _, e := range toMerge {
		touched[e.relFile] = struct{}{}
	}
	for rel := range touched {
		kept := keepByFile[rel]
		msgsKeep := make([]*message.Msg, 0, len(kept))
		marksKeep := make([][]string, 0, len(kept))
		for _, e := range kept {
			msgsKeep = append(msgsKeep, e.msg)
			marksKeep = append(marksKeep, e.marks)
		}
		if err := m.rewriteLongTermFileLocked(rel, msgsKeep, marksKeep); err != nil {
			return err
		}
	}

	chunkID := fmt.Sprintf("chunk-%s", time.Now().In(m.timezone).Format("20060102-150405"))
	if err := m.writeLongTermSummariesLocked(chunkID, merged, nil); err != nil {
		return err
	}
	m.meta.Stats.LastCompactionAt = time.Now().Format(time.RFC3339)
	return m.rebuildIndexAndStats()
}

type longTermEntry struct {
	msg     *message.Msg
	marks   []string
	relFile string
	bytes   int64
	timeKey string
}

func (m *MarkdownTieredMemory) collectLongTermEntriesLocked() ([]longTermEntry, error) {
	dir := m.longTermDir()
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var entries []longTermEntry
	for _, f := range files {
		if f.IsDir() || !strings.HasSuffix(f.Name(), ".md") {
			continue
		}
		rel := m.relLongTermFile(f.Name())
		path := filepath.Join(m.basePath, rel)
		info, err := f.Info()
		if err != nil {
			return nil, err
		}
		msgs, marks, err := m.readMarkdownFile(path)
		if err != nil {
			return nil, err
		}
		per := info.Size() / int64(max(1, len(msgs)))
		for i, msg := range msgs {
			entries = append(entries, longTermEntry{
				msg:     msg,
				marks:   marks[i],
				relFile: rel,
				bytes:   per,
				timeKey: msg.Timestamp,
			})
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].timeKey < entries[j].timeKey
	})
	return entries, nil
}

func (m *MarkdownTieredMemory) compactionRemoveCount(current, maxEntries int, threshold float64) int {
	if threshold <= 0 {
		threshold = 0.2
	}
	if maxEntries > 0 && float64(current) > float64(maxEntries)*(1+threshold) {
		return int(float64(current) * threshold)
	}
	if maxEntries > 0 {
		return 0
	}
	if float64(current) > 0 {
		return int(float64(current) * threshold)
	}
	return 0
}

func (m *MarkdownTieredMemory) rewriteLongTermFileLocked(rel string, msgs []*message.Msg, marks [][]string) error {
	sections := make([]string, 0, len(msgs))
	for i, msg := range msgs {
		mk := []string{}
		if i < len(marks) {
			mk = marks[i]
		}
		sourceDate, _ := msg.Metadata["source_date"].(string)
		sec, err := encodeMsgSection(msg, mk, tierLongTerm, kindSummary, sourceDate, nil)
		if err != nil {
			return err
		}
		sections = append(sections, sec)
		m.setIndexEntry(msg.ID, tierLongTerm, rel, i)
	}
	content := joinMsgSections(sections)
	path := filepath.Join(m.basePath, rel)
	if len(sections) == 0 {
		return os.Remove(path)
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

// GetMessages returns the AGENTS.md system prompt (when non-empty), then short-term messages
// and long-term summary facts sorted by timestamp. See Size for how this differs from stored entry count.
func (m *MarkdownTieredMemory) GetMessages() []*message.Msg {
	msgs, err := m.GetMemory(context.Background(), "", "", false)
	if err != nil {
		return nil
	}
	return msgs
}

// GetMemory retrieves messages with optional mark filtering.
// When basePath/AGENTS.md has content, it is always prepended as a system message (re-read on each call),
// regardless of mark filters. prependSummary is ignored; long-term facts are already included when loading all tiers.
// The prepended system message is not counted by Size.
func (m *MarkdownTieredMemory) GetMemory(ctx context.Context, mark string, excludeMark string, _ bool) ([]*message.Msg, error) {
	return m.loadAllMessages(ctx, mark, excludeMark, false)
}

func (m *MarkdownTieredMemory) loadAllMessages(_ context.Context, mark, excludeMark string, shortOnly bool) ([]*message.Msg, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var result []*message.Msg
	if err := m.walkTierLocked(m.shortTermDir(), tierShortTerm, mark, excludeMark, &result); err != nil {
		return nil, err
	}
	if !shortOnly {
		if err := m.walkTierLocked(m.longTermDir(), tierLongTerm, mark, excludeMark, &result); err != nil {
			return nil, err
		}
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].Timestamp < result[j].Timestamp
	})
	return m.prependAgentsMDLocked(result)
}

func (m *MarkdownTieredMemory) walkTierLocked(dir, tier, mark, excludeMark string, out *[]*message.Msg) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".md") {
			continue
		}
		msgs, marks, err := m.readMarkdownFile(filepath.Join(dir, ent.Name()))
		if err != nil {
			return err
		}
		for i, msg := range msgs {
			if !messageMatchesMarks(marks[i], mark, excludeMark) {
				continue
			}
			if msg.Metadata == nil {
				msg.Metadata = make(map[string]any)
			}
			if _, ok := msg.Metadata["tier"]; !ok {
				msg.Metadata["tier"] = tier
			}
			*out = append(*out, msg)
		}
	}
	return nil
}

func messageMatchesMarks(marks []string, required, excluded string) bool {
	if required != "" {
		found := false
		for _, mk := range marks {
			if mk == required {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	if excluded != "" {
		for _, mk := range marks {
			if mk == excluded {
				return false
			}
		}
	}
	return true
}

// Clear removes all short-term, long-term, and meta index data. basePath/AGENTS.md is not removed.
func (m *MarkdownTieredMemory) Clear(_ context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	for _, sub := range []string{"short-term", "long-term"} {
		dir := filepath.Join(m.basePath, sub)
		entries, err := os.ReadDir(dir)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		for _, ent := range entries {
			if ent.IsDir() {
				continue
			}
			if err := os.Remove(filepath.Join(dir, ent.Name())); err != nil {
				return err
			}
		}
	}
	m.meta = newMarkdownMeta(m.timezone.String())
	return m.saveMeta()
}

// Delete removes messages by ID.
func (m *MarkdownTieredMemory) Delete(ctx context.Context, msgIDs []string) (int, error) {
	if len(msgIDs) == 0 {
		return 0, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.deleteMessagesLocked(ctx, msgIDs)
}

func (m *MarkdownTieredMemory) deleteMessagesLocked(_ context.Context, msgIDs []string) (int, error) {
	idSet := make(map[string]struct{}, len(msgIDs))
	for _, id := range msgIDs {
		idSet[id] = struct{}{}
	}
	removed := 0
	for _, sub := range []string{"short-term", "long-term"} {
		dir := filepath.Join(m.basePath, sub)
		entries, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return removed, err
		}
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".md") {
				continue
			}
			path := filepath.Join(dir, ent.Name())
			msgs, marks, err := m.readMarkdownFile(path)
			if err != nil {
				return removed, err
			}
			keepMsgs := make([]*message.Msg, 0, len(msgs))
			keepMarks := make([][]string, 0, len(msgs))
			for i, msg := range msgs {
				if _, ok := idSet[msg.ID]; ok {
					removed++
					m.removeIndexEntries(msg.ID)
					continue
				}
				keepMsgs = append(keepMsgs, msg)
				keepMarks = append(keepMarks, marks[i])
			}
			if removed == 0 && len(keepMsgs) == len(msgs) {
				continue
			}
			if len(keepMsgs) == 0 {
				if err := os.Remove(path); err != nil {
					return removed, err
				}
				continue
			}
			if err := m.rewriteTierFileLocked(sub, ent.Name(), keepMsgs, keepMarks); err != nil {
				return removed, err
			}
		}
	}
	if err := m.rebuildIndexAndStats(); err != nil {
		return removed, err
	}
	if err := m.saveMeta(); err != nil {
		return removed, err
	}
	return removed, nil
}

func (m *MarkdownTieredMemory) rewriteTierFileLocked(sub, filename string, msgs []*message.Msg, marks [][]string) error {
	tier := tierShortTerm
	kind := kindMessage
	if sub == "long-term" {
		tier = tierLongTerm
		kind = kindSummary
	}
	sections := make([]string, 0, len(msgs))
	rel := filepath.ToSlash(filepath.Join(sub, filename))
	for i, msg := range msgs {
		mk := []string{}
		if i < len(marks) {
			mk = marks[i]
		}
		sourceDate, _ := msg.Metadata["source_date"].(string)
		sec, err := encodeMsgSection(msg, mk, tier, kind, sourceDate, nil)
		if err != nil {
			return err
		}
		sections = append(sections, sec)
		m.setIndexEntry(msg.ID, tier, rel, i)
	}
	content := joinMsgSections(sections)
	return os.WriteFile(filepath.Join(m.basePath, rel), []byte(content), 0o644)
}

// DeleteByMark removes messages that contain any of the given marks.
func (m *MarkdownTieredMemory) DeleteByMark(ctx context.Context, marks []string) (int, error) {
	if len(marks) == 0 {
		return 0, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	markSet := make(map[string]struct{}, len(marks))
	for _, mk := range marks {
		markSet[mk] = struct{}{}
	}
	removed := 0
	for _, sub := range []string{"short-term", "long-term"} {
		dir := filepath.Join(m.basePath, sub)
		entries, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return removed, err
		}
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".md") {
				continue
			}
			path := filepath.Join(dir, ent.Name())
			msgs, msgMarks, err := m.readMarkdownFile(path)
			if err != nil {
				return removed, err
			}
			keepMsgs := make([]*message.Msg, 0, len(msgs))
			keepMarks := make([][]string, 0, len(msgs))
			for i, msg := range msgs {
				if hasAnyMark(msgMarks[i], markSet) {
					removed++
					m.removeIndexEntries(msg.ID)
					continue
				}
				keepMsgs = append(keepMsgs, msg)
				keepMarks = append(keepMarks, msgMarks[i])
			}
			if len(keepMsgs) == len(msgs) {
				continue
			}
			if len(keepMsgs) == 0 {
				if err := os.Remove(path); err != nil {
					return removed, err
				}
				continue
			}
			if err := m.rewriteTierFileLocked(sub, ent.Name(), keepMsgs, keepMarks); err != nil {
				return removed, err
			}
		}
	}
	if err := m.rebuildIndexAndStats(); err != nil {
		return removed, err
	}
	if err := m.saveMeta(); err != nil {
		return removed, err
	}
	return removed, nil
}

func hasAnyMark(marks []string, set map[string]struct{}) bool {
	for _, mk := range marks {
		if _, ok := set[mk]; ok {
			return true
		}
	}
	return false
}

// Size returns the number of messages stored under short-term/ and long-term/ only.
// It does not count the virtual system message from AGENTS.md; use len(GetMemory(...)) when you need
// the size of the context actually passed to the model (which may be Size plus one).
func (m *MarkdownTieredMemory) Size() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	count := 0
	for _, sub := range []string{"short-term", "long-term"} {
		dir := filepath.Join(m.basePath, sub)
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".md") {
				continue
			}
			msgs, _, err := m.readMarkdownFile(filepath.Join(dir, ent.Name()))
			if err != nil {
				continue
			}
			count += len(msgs)
		}
	}
	return count
}

// ToStrList converts messages returned by GetMemory to text strings (includes AGENTS.md when present; see Size).
func (m *MarkdownTieredMemory) ToStrList() []string {
	msgs, err := m.GetMemory(context.Background(), "", "", false)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(msgs))
	for _, msg := range msgs {
		out = append(out, msg.GetTextContent())
	}
	return out
}

// UpdateCompressedSummary is a no-op. Session-level summaries are not stored in meta;
// use long-term summary facts instead.
func (m *MarkdownTieredMemory) UpdateCompressedSummary(_ context.Context, _ string) error {
	return nil
}

// UpdateMessagesMark updates marks on messages matched by IDs and/or oldMark.
func (m *MarkdownTieredMemory) UpdateMessagesMark(ctx context.Context, newMark string, oldMark string, msgIDs []string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	idSet := make(map[string]struct{}, len(msgIDs))
	for _, id := range msgIDs {
		idSet[id] = struct{}{}
	}
	updated := 0
	for _, sub := range []string{"short-term", "long-term"} {
		dir := filepath.Join(m.basePath, sub)
		entries, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return updated, err
		}
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".md") {
				continue
			}
			path := filepath.Join(dir, ent.Name())
			msgs, marks, err := m.readMarkdownFile(path)
			if err != nil {
				return updated, err
			}
			changed := false
			for i, msg := range msgs {
				if len(msgIDs) > 0 {
					if _, ok := idSet[msg.ID]; !ok {
						continue
					}
				}
				if oldMark != "" && !containsMark(marks[i], oldMark) {
					continue
				}
				marks[i] = updateMarkList(marks[i], oldMark, newMark)
				changed = true
				updated++
			}
			if !changed {
				continue
			}
			if err := m.rewriteTierFileLocked(sub, ent.Name(), msgs, marks); err != nil {
				return updated, err
			}
		}
	}
	if err := m.saveMeta(); err != nil {
		return updated, err
	}
	_ = ctx
	return updated, nil
}

func containsMark(marks []string, mark string) bool {
	for _, mk := range marks {
		if mk == mark {
			return true
		}
	}
	return false
}

func updateMarkList(marks []string, oldMark, newMark string) []string {
	out := make([]string, 0, len(marks))
	for _, mk := range marks {
		if mk == oldMark {
			continue
		}
		out = append(out, mk)
	}
	if newMark != "" && !containsMark(out, newMark) {
		out = append(out, newMark)
	}
	return out
}

func (m *MarkdownTieredMemory) rebuildIndexAndStats() error {
	if m.meta == nil {
		m.meta = newMarkdownMeta(m.timezone.String())
	}
	m.meta.Index = make(map[string]markdownIndexEntry)
	var entryCount int64
	var byteCount int64
	for _, spec := range []struct {
		dir  string
		tier string
		sub  string
	}{
		{m.shortTermDir(), tierShortTerm, "short-term"},
		{m.longTermDir(), tierLongTerm, "long-term"},
	} {
		entries, err := os.ReadDir(spec.dir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".md") {
				continue
			}
			rel := filepath.ToSlash(filepath.Join(spec.sub, ent.Name()))
			path := filepath.Join(m.basePath, rel)
			info, err := ent.Info()
			if err != nil {
				return err
			}
			if spec.tier == tierLongTerm {
				byteCount += info.Size()
			}
			msgs, _, err := m.readMarkdownFile(path)
			if err != nil {
				return err
			}
			if spec.tier == tierLongTerm {
				entryCount += int64(len(msgs))
			}
			for i, msg := range msgs {
				m.meta.Index[msg.ID] = markdownIndexEntry{
					Tier:    spec.tier,
					File:    rel,
					Section: i,
				}
			}
		}
	}
	m.meta.Stats.LongTermEntryCount = entryCount
	m.meta.Stats.LongTermBytes = byteCount
	return m.saveMeta()
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
