package election

import (
	"context"
	"errors"
	"testing"

	"github.com/GT-SASE/buzz/sites/backend/internal/notify"
)

func TestNoNotifierIsNoAnnouncer(t *testing.T) {
	// A nil *Notifier must not become a non-nil Announcer: the shadow stack is
	// given none, and the flow tells nobody when it has none.
	if a := NewAnnouncer(nil, nil); a != nil {
		t.Errorf("NewAnnouncer(nil) = %#v, want a nil Announcer", a)
	}
	if a := NewAnnouncer(&notify.Notifier{}, nil); a == nil {
		t.Error("NewAnnouncer with a notifier is nil")
	}
}

func TestAnnouncerAnswersTheNoticeOfTheFlow(t *testing.T) {
	a := NewAnnouncer(&notify.Notifier{}, nil)

	// A phase nobody is told about: no lookup, no notice.
	called := false
	got := a.Phase(t.Context(), "Board", Closed, func(context.Context) ([]Recipient, error) {
		called = true
		return nil, nil
	})
	if got != (Notice{Channel: "off"}) || called {
		t.Errorf("closed: notice %+v, looked up %v, want nobody told", got, called)
	}

	// A lookup that fails is one failure, as the officer is still told.
	got = a.Phase(t.Context(), "Board", Voting, func(context.Context) ([]Recipient, error) {
		return nil, errors.New("connection reset")
	})
	if got != (Notice{Failed: 1, Channel: "off"}) {
		t.Errorf("failed lookup: notice %+v", got)
	}
}
