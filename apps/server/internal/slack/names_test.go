package slack

import (
	"context"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/connect"
)

func TestAPersonSlackCannotNameIsLeftUnnamedSoTheStoredNameStays(t *testing.T) {
	f := workspace(t)
	f.convs = append(f.convs, map[string]any{"id": "D2", "is_im": true, "user": "UGONE"})
	c := f.connector(t)
	chats, err := c.Chats(context.Background(), connect.Fields{"token": token})
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range chats {
		if ch.Ref == "D2" && ch.Name != "" {
			t.Fatalf("an unresolved person is named %q, which would replace the stored name", ch.Name)
		}
		if ch.Ref == "D1" && ch.Name != "Ana Ruiz" {
			t.Fatalf("dm = %+v", ch)
		}
	}
}
