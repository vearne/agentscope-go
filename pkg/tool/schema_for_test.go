package tool

import (
	"reflect"
	"testing"
	"time"
)

type schemaAddress struct {
	City string `json:"city"`
}

type schemaPerson struct {
	Name     string            `json:"name" description:"full name"`
	Age      uint8             `json:"age"`
	Role     string            `json:"role" enum:"admin, user"`
	Address  *schemaAddress    `json:"address,omitempty"`
	Tags     []string          `json:"tags,omitempty"`
	Friends  []schemaPerson    `json:"friends,omitempty"`
	Extra    map[string]int    `json:"extra,omitempty"`
	Birthday time.Time         `json:"birthday,omitempty"`
	Any      interface{}       `json:"any,omitempty"`
	secret   string            //nolint:unused
	Labels   map[string]string `json:"-"`
}

func TestSchemaFor_Nested(t *testing.T) {
	s := SchemaFor(&schemaPerson{})
	props := s["properties"].(map[string]interface{})

	if _, ok := props["secret"]; ok {
		t.Fatal("unexported field must be skipped")
	}
	if _, ok := props["Labels"]; ok {
		t.Fatal(`json:"-" field must be skipped`)
	}
	if !reflect.DeepEqual(s["required"], []string{"name", "age", "role"}) {
		t.Fatalf("required: %v", s["required"])
	}
	if props["age"].(map[string]interface{})["type"] != "integer" {
		t.Fatalf("uint should be integer: %v", props["age"])
	}
	if enum := props["role"].(map[string]interface{})["enum"].([]interface{}); enum[1] != "user" {
		t.Fatalf("enum: %v", enum)
	}
	addr := props["address"].(map[string]interface{})
	if addr["type"] != "object" || addr["properties"].(map[string]interface{})["city"] == nil {
		t.Fatalf("nested struct: %v", addr)
	}
	tags := props["tags"].(map[string]interface{})
	if tags["items"].(map[string]interface{})["type"] != "string" {
		t.Fatalf("array items: %v", tags)
	}
	friends := props["friends"].(map[string]interface{})["items"].(map[string]interface{})
	if friends["type"] != "object" {
		t.Fatalf("recursive type should terminate as object: %v", friends)
	}
	if props["extra"].(map[string]interface{})["additionalProperties"].(map[string]interface{})["type"] != "integer" {
		t.Fatalf("map values: %v", props["extra"])
	}
	if props["birthday"].(map[string]interface{})["format"] != "date-time" {
		t.Fatalf("time: %v", props["birthday"])
	}
	if SchemaFor(reflect.TypeOf(schemaAddress{}))["type"] != "object" {
		t.Fatal("reflect.Type input")
	}
}
