package app

import (
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

func TestEverySourceThatSignsInWithATokenHasAConnector(t *testing.T) {
	got := newConnectors(time.Now)
	for _, kind := range []sources.Kind{sources.KindGitHub, sources.KindJira, sources.KindBitbucket, sources.KindSlack, sources.KindDiscord} {
		if got[kind] == nil {
			t.Errorf("no connector for %s", kind)
		}
	}
}
