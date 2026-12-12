package gmail

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"golang.org/x/oauth2"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/syncer"
)

// Poller reads new mail for one connected Gmail source; its cursor is the newest message time in milliseconds.
type Poller struct {
	OAuth *OAuth
	API   string
	Now   func() time.Time
}

func (p Poller) Poll(ctx context.Context, src sources.Source, credentials []byte, cursor string) (syncer.Batch, error) {
	var tok oauth2.Token
	if err := json.Unmarshal(credentials, &tok); err != nil || tok.RefreshToken == "" {
		return syncer.Batch{}, errors.New("gmail credentials are missing; reconnect the source")
	}
	httpClient, tokens := p.OAuth.HTTPClient(ctx, &tok)
	since := p.Now().Add(-24 * time.Hour)
	if ms, err := strconv.ParseInt(cursor, 10, 64); err == nil {
		since = time.UnixMilli(ms)
	}
	msgs, newest, err := Client{HTTP: httpClient, Base: p.API, Now: p.Now}.Fetch(ctx, src.Account, since)
	if err != nil {
		return syncer.Batch{}, err
	}
	batch := syncer.Batch{Messages: msgs, Cursor: strconv.FormatInt(newest.UnixMilli(), 10)}
	if current, err := tokens.Token(); err == nil && current.AccessToken != tok.AccessToken {
		if batch.Credentials, err = json.Marshal(current); err != nil { //nolint:gosec // the syncer seals it
			return syncer.Batch{}, err
		}
	}
	return batch, nil
}
