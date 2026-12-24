package api

import (
	"context"
	"errors"
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/Gabo-div/n8n-assistant/server/internal/integrations"
	"github.com/Gabo-div/n8n-assistant/server/internal/integrations/gateway"
)

// forPrograms reports whether a path is meant for the integrations API rather than the web app, however it is
// spelled: the web app would otherwise answer "//integrations/v1" with HTML.
func forPrograms(requested string) bool {
	under := func(p string) bool { return p == gateway.Prefix || strings.HasPrefix(p, gateway.Prefix+"/") }
	// As sent too: that is what Gin routes to the door, "/../" and all.
	return under(requested) || under(path.Clean("/"+requested))
}

// integrationAccess lets a request through only with an integration's key, never the session cookie. Calls are
// counted by integration, so a new key does not start a new budget.
func (h *handlers) integrationAccess(c *gin.Context) {
	ctx := c.Request.Context()
	if secret, ok := bearer(c.Request); ok {
		in, err := h.d.Integrations.VerifyKey(ctx, secret)
		switch {
		case err == nil:
			if !h.d.IntegrationCalls.AllowMember(strconv.FormatInt(in.ID, 10)) {
				tooManyCalls(c)
				return
			}
			// For a call that waits, which must stop answering once the key stops working.
			again := func(ctx context.Context) error {
				_, err := h.d.Integrations.VerifyKey(ctx, secret)
				return err
			}
			c.Request = c.Request.WithContext(gateway.WithIntegration(ctx, in, again))
			c.Next()
			return
		case !errors.Is(err, integrations.ErrNoKey):
			internal(c, err)
			return
		}
	}
	denyBearer(c, h.d.IntegrationFailures)
}

func tooManyCalls(c *gin.Context) {
	c.Header("Retry-After", "1")
	fail(c, http.StatusTooManyRequests, "too many requests, slow down")
}
