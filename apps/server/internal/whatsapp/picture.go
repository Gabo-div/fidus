package whatsapp

import (
	"context"
	"errors"
	"net/http"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"

	"github.com/Gabo-div/n8n-assistant/server/internal/pictures"
)

// Picture downloads the small profile picture of a person, group or channel the account can see.
func (m *Manager) Picture(ctx context.Context, id int64, ref string) ([]byte, error) {
	m.mu.Lock()
	cli := m.clients[id]
	m.mu.Unlock()
	if cli == nil || !cli.IsConnected() {
		return nil, errors.New("whatsapp: the source is not connected")
	}
	jid, err := types.ParseJID(ref)
	if err != nil {
		return nil, pictures.ErrNone
	}
	var link string
	if jid.Server == types.NewsletterServer {
		info, err := cli.GetNewsletterInfo(ctx, jid)
		if err != nil {
			return nil, err
		}
		link = info.ThreadMeta.Preview.URL
		if link == "" && info.ThreadMeta.Preview.DirectPath != "" {
			link = "https://mmg.whatsapp.net" + info.ThreadMeta.Preview.DirectPath
		}
	} else {
		info, err := cli.GetProfilePictureInfo(ctx, jid, &whatsmeow.GetProfilePictureParams{Preview: true})
		if errors.Is(err, whatsmeow.ErrProfilePictureNotSet) || errors.Is(err, whatsmeow.ErrProfilePictureUnauthorized) || (err == nil && info == nil) {
			return nil, pictures.ErrNone
		}
		if err != nil {
			return nil, err
		}
		link = info.URL
	}
	return pictures.Download(ctx, pictureClient, link, ".whatsapp.net")
}

var pictureClient = &http.Client{Timeout: 20 * time.Second}
