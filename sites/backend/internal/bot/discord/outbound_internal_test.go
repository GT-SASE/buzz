package discord

import "testing"

func TestShapeOfReadsTheExactKeysDiscordReads(t *testing.T) {
	// encoding/json would match "TYPE" to the type field and let the last one win.
	shape := shapeOf([]byte(`{"type":7,"TYPE":4,"data":{"flags":64}}`))
	if shape.Type != ResponseUpdateMessage || shape.isDirect() {
		t.Errorf("shape = %+v, direct %t", shape, shape.isDirect())
	}
	if shape := shapeOf([]byte(`{"type":4,"data":{"flags":64}}`)); !shape.isEphemeralFirst() {
		t.Errorf("an ephemeral reply read as %+v", shape)
	}
	for _, payload := range []string{``, `[]`, `"x"`, `{"type":"4"}`, `{"type":4.5}`} {
		if shape := shapeOf([]byte(payload)); shape.isDirect() {
			t.Errorf("%q read as direct", payload)
		}
	}
}

func TestJSONIsACopy(t *testing.T) {
	body := DeferredReply()
	copied := body.JSON()
	copied[0] = '['

	if got := string(body.JSON()); got != `{"type":5}` {
		t.Errorf("writing through JSON() changed the body: %s", got)
	}
}
