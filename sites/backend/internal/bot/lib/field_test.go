package lib

import (
	"encoding/json"
	"testing"
)

func decode(t *testing.T, text string) any {
	t.Helper()
	var value any
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func TestField(t *testing.T) {
	t.Parallel()

	t.Run("reads a field of an object", func(t *testing.T) {
		if got := Field(decode(t, `{"id":"7","nested":{"a":1}}`), "id"); got != "7" {
			t.Errorf("got %v", got)
		}
	})

	t.Run("gives nil for an absent field and for anything but an object", func(t *testing.T) {
		for _, text := range []string{`{}`, `{"id":null}`, `[1,2]`, `"id"`, `7`, `true`, `null`} {
			if got := Field(decode(t, text), "id"); got != nil {
				t.Errorf("%s: got %v", text, got)
			}
		}
		if got := Field(nil, "id"); got != nil {
			t.Errorf("nil: got %v", got)
		}
	})

	t.Run("reads nothing from the prototype", func(t *testing.T) {
		for _, name := range []string{"constructor", "toString", "__proto__"} {
			if got := Field(decode(t, `{}`), name); got != nil {
				t.Errorf("%s: got %v", name, got)
			}
		}
	})
}

func TestFieldOK(t *testing.T) {
	t.Parallel()

	t.Run("tells an absent field from a JSON null", func(t *testing.T) {
		object := decode(t, `{"role":null}`)
		if value, ok := FieldOK(object, "role"); !ok || value != nil {
			t.Errorf("null: got %v, %t", value, ok)
		}
		if _, ok := FieldOK(object, "other"); ok {
			t.Error("absent: reported present")
		}
		if _, ok := FieldOK(decode(t, `[1]`), "0"); ok {
			t.Error("array: reported present")
		}
	})
}
