package memory

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

const metaFileName = "meta.json"

type markdownMeta struct {
	Version  int    `json:"version"`
	Timezone string `json:"timezone,omitempty"`
	Stats    struct {
		LongTermEntryCount int64  `json:"long_term_entry_count"`
		LongTermBytes      int64  `json:"long_term_bytes"`
		LastPromotionAt    string `json:"last_promotion_at,omitempty"`
		LastCompactionAt   string `json:"last_compaction_at,omitempty"`
	} `json:"stats"`
	Index map[string]markdownIndexEntry `json:"index"`
}

type markdownIndexEntry struct {
	Tier    string `json:"tier"`
	File    string `json:"file"`
	Section int    `json:"section"`
}

func newMarkdownMeta(timezone string) *markdownMeta {
	return &markdownMeta{
		Version:  1,
		Timezone: timezone,
		Index:    make(map[string]markdownIndexEntry),
	}
}

func (m *MarkdownTieredMemory) metaPath() string {
	return filepath.Join(m.basePath, metaFileName)
}

func (m *MarkdownTieredMemory) loadMeta() error {
	data, err := os.ReadFile(m.metaPath())
	if err != nil {
		if os.IsNotExist(err) {
			m.meta = newMarkdownMeta(m.timezone.String())
			return nil
		}
		return fmt.Errorf("read meta: %w", err)
	}
	var meta markdownMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return fmt.Errorf("unmarshal meta: %w", err)
	}
	if meta.Index == nil {
		meta.Index = make(map[string]markdownIndexEntry)
	}
	m.meta = &meta
	return nil
}

func (m *MarkdownTieredMemory) saveMeta() error {
	if m.meta == nil {
		m.meta = newMarkdownMeta(m.timezone.String())
	}
	data, err := json.MarshalIndent(m.meta, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal meta: %w", err)
	}
	if err := os.WriteFile(m.metaPath(), data, 0o644); err != nil {
		return fmt.Errorf("write meta: %w", err)
	}
	return nil
}

func (m *MarkdownTieredMemory) setIndexEntry(msgID, tier, relFile string, section int) {
	if m.meta == nil {
		m.meta = newMarkdownMeta(m.timezone.String())
	}
	if m.meta.Index == nil {
		m.meta.Index = make(map[string]markdownIndexEntry)
	}
	m.meta.Index[msgID] = markdownIndexEntry{
		Tier:    tier,
		File:    relFile,
		Section: section,
	}
}

func (m *MarkdownTieredMemory) removeIndexEntries(msgIDs ...string) {
	for _, id := range msgIDs {
		delete(m.meta.Index, id)
	}
}
