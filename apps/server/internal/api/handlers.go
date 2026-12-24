package api

import (
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-playground/validator/v10"

	"github.com/Gabo-div/n8n-assistant/server/internal/activity"
	"github.com/Gabo-div/n8n-assistant/server/internal/auth"
	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

type TaskFilter struct {
	Status tasks.Status `form:"status" binding:"omitempty,oneof=review todo doing waiting done"`
	Area   string       `form:"area" binding:"max=100"`
}

type ActivityQuery struct {
	Limit int `form:"limit" binding:"omitempty,min=1,max=100"`
}

type StatsQuery struct {
	Days int `form:"days" binding:"omitempty,oneof=7 14 30"`
}

type FactFilter struct {
	Status memory.Status `form:"status" binding:"omitempty,oneof=proposed confirmed"`
	Area   string        `form:"area" binding:"max=100"`
}

type handlers struct {
	d      Deps
	cookie string
	listed listings
	// oneReader is held from the check to the store, where an output is made and where a bot is set or removed,
	// so that two requests at once cannot both have one bot.
	oneReader sync.Mutex
}

const sessionKey = "session"

func fail(c *gin.Context, status int, message string) {
	c.AbortWithStatusJSON(status, ErrorResponse{Error: message})
}

func bindFailed(c *gin.Context, err error) {
	var invalid validator.ValidationErrors
	if errors.As(err, &invalid) {
		fail(c, http.StatusUnprocessableEntity, invalid.Error())
		return
	}
	fail(c, http.StatusBadRequest, "malformed request")
}

func internal(c *gin.Context, err error) {
	_ = c.Error(err)
	fail(c, http.StatusInternalServerError, "internal error")
}

func pathID(c *gin.Context) (int64, bool) {
	var p struct {
		ID int64 `uri:"id" binding:"required,min=1"`
	}
	if err := c.ShouldBindUri(&p); err != nil {
		fail(c, http.StatusNotFound, "not found")
		return 0, false
	}
	return p.ID, true
}

func (h *handlers) requireSession(c *gin.Context) {
	token, err := c.Cookie(h.cookie)
	if err != nil {
		fail(c, http.StatusUnauthorized, "not signed in")
		return
	}
	session, err := h.d.Auth.Authenticate(c.Request.Context(), token)
	if errors.Is(err, auth.ErrNoSession) {
		fail(c, http.StatusUnauthorized, "not signed in")
		return
	}
	if err != nil {
		internal(c, err)
		return
	}
	c.Set(sessionKey, session)
	c.Next()
}

// proxyPeer is the address a request has when Docker forwards it from a published port: the container's default
// gateway. Fidus is published only on the host's loopback, where tailscale serve is the client. Outside a container
// the default gateway is a router, which is never trusted.
var proxyPeer = func() netip.Addr {
	_, err := os.Stat("/.dockerenv")
	routes, _ := os.ReadFile("/proc/net/route")
	return containerGateway(err == nil, string(routes))
}()

func containerGateway(inContainer bool, routes string) netip.Addr {
	if !inContainer {
		return netip.Addr{}
	}
	return defaultGateway(routes)
}

// defaultGateway reads the default route's gateway from a /proc/net/route table.
func defaultGateway(routes string) netip.Addr {
	for _, line := range strings.Split(routes, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || f[1] != "00000000" {
			continue
		}
		gw, err := hex.DecodeString(f[2])
		if err != nil || len(gw) != 4 || slices.Equal(gw, []byte{0, 0, 0, 0}) {
			continue
		}
		return netip.AddrFrom4([4]byte{gw[3], gw[2], gw[1], gw[0]})
	}
	return netip.Addr{}
}

// clientIdentity names who is signing in. Only a request from loopback or from the Docker gateway came through
// tailscale serve, so only then are its identity and forwarding headers trusted.
func clientIdentity(r *http.Request) string {
	key, _ := identityBehind(r, proxyPeer)
	return key
}

// identityBehind names the client and says whether the proxy vouches for it as a tailnet user. tailscale serve
// replaces Tailscale-User-Login and X-Forwarded-For, so neither can be set by the client.
func identityBehind(r *http.Request, proxy netip.Addr) (string, bool) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return host, false
	}
	if addr = addr.Unmap(); !addr.IsLoopback() && (!proxy.IsValid() || addr != proxy) {
		return host, false
	}
	if user := strings.TrimSpace(r.Header.Get("Tailscale-User-Login")); user != "" {
		return user, true
	}
	first, _, _ := strings.Cut(r.Header.Get("X-Forwarded-For"), ",")
	if addr, err := netip.ParseAddr(strings.TrimSpace(first)); err == nil {
		return addr.String(), false
	}
	return host, false
}

func rateLimit(l *auth.Limiter) gin.HandlerFunc {
	return func(c *gin.Context) {
		key, member := identityBehind(c.Request, proxyPeer)
		allow := l.Allow
		if member {
			allow = l.AllowMember
		}
		if !allow(key) {
			tooManyAttempts(c)
			return
		}
		c.Next()
	}
}

func tooManyAttempts(c *gin.Context) {
	fail(c, http.StatusTooManyRequests, "too many attempts, try again later")
}

func (h *handlers) setSessionCookie(c *gin.Context, value string, maxAge int) {
	// Secure is off only when the owner sets ASSISTANT_INSECURE_COOKIES for local development.
	http.SetCookie(c.Writer, &http.Cookie{ //nolint:gosec
		Name:     h.cookie,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   h.d.SecureCookies,
		SameSite: http.SameSiteStrictMode,
	})
}

func (h *handlers) health(c *gin.Context) {
	c.JSON(http.StatusOK, Health{OK: true})
}

func (h *handlers) login(c *gin.Context) {
	var req LoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	token, err := h.d.Auth.Login(c.Request.Context(), req.Username, req.Password, req.Code)
	if errors.Is(err, auth.ErrThrottled) {
		tooManyAttempts(c)
		return
	}
	if errors.Is(err, auth.ErrInvalidCredentials) {
		h.d.Limiter.Fail()
		fail(c, http.StatusUnauthorized, "wrong username, password or code")
		return
	}
	if err != nil {
		internal(c, err)
		return
	}
	h.setSessionCookie(c, token, int(auth.SessionMax/time.Second))
	c.Status(http.StatusNoContent)
}

func (h *handlers) me(c *gin.Context) {
	c.JSON(http.StatusOK, Me{Username: c.MustGet(sessionKey).(auth.Session).Username})
}

func (h *handlers) logout(c *gin.Context) {
	token, _ := c.Cookie(h.cookie)
	if err := h.d.Auth.Logout(c.Request.Context(), token); err != nil {
		internal(c, err)
		return
	}
	h.setSessionCookie(c, "", -1)
	c.Status(http.StatusNoContent)
}

func taskFailed(c *gin.Context, err error) {
	switch {
	case errors.Is(err, tasks.ErrNotFound):
		fail(c, http.StatusNotFound, "task not found")
	case errors.Is(err, tasks.ErrInvalidMove):
		fail(c, http.StatusUnprocessableEntity, "after_id must be another task in the target column")
	case errors.Is(err, tasks.ErrNotProposal):
		fail(c, http.StatusConflict, "only proposals can be accepted or discarded")
	case errors.Is(err, tasks.ErrNotLikelyDone):
		fail(c, http.StatusConflict, "only tasks marked as probably done can be reopened")
	case errors.Is(err, tasks.ErrRepeatNeedsDue):
		fail(c, http.StatusUnprocessableEntity, "a repeating task needs a date")
	case errors.Is(err, tasks.ErrCannotSnooze):
		fail(c, http.StatusConflict, "only proposals and open tasks can be snoozed")
	case errors.Is(err, tasks.ErrSnoozeInPast):
		fail(c, http.StatusUnprocessableEntity, "until must be in the future")
	case errors.Is(err, tasks.ErrBadRepeat):
		fail(c, http.StatusUnprocessableEntity, "repeat must be daily, weekly, monthly or yearly")
	case errors.Is(err, tasks.ErrNoProposedDue):
		fail(c, http.StatusConflict, "no new date was proposed for this task")
	default:
		internal(c, err)
	}
}

func (h *handlers) listTasks(c *gin.Context) {
	var f TaskFilter
	if err := c.ShouldBindQuery(&f); err != nil {
		bindFailed(c, err)
		return
	}
	list, err := h.d.Tasks.List(c.Request.Context(), tasks.Filter{Status: f.Status, Area: f.Area})
	if err != nil {
		internal(c, err)
		return
	}
	c.JSON(http.StatusOK, TaskList{Tasks: list})
}

func (h *handlers) createTask(c *gin.Context) {
	var req CreateTaskRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	t, err := h.d.Tasks.Create(c.Request.Context(), tasks.New{
		Title: req.Title, Notes: req.Notes, Status: req.Status, Area: req.Area, Priority: req.Priority, Due: req.Due, Repeat: req.Repeat,
	})
	if err != nil {
		taskFailed(c, err)
		return
	}
	c.JSON(http.StatusCreated, t)
}

func (h *handlers) updateTask(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req UpdateTaskRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	p := tasks.Patch{Title: req.Title, Notes: req.Notes, Area: req.Area, Due: req.Due, ClearDue: req.ClearDue}
	if req.Priority != nil {
		priority := *req.Priority
		if priority == "none" {
			priority = ""
		}
		p.Priority = &priority
	}
	if req.Repeat != nil {
		repeat := tasks.Repeat(*req.Repeat)
		if repeat == "none" {
			repeat = tasks.RepeatNone
		}
		p.Repeat = &repeat
	}
	t, err := h.d.Tasks.Update(c.Request.Context(), id, p)
	if err != nil {
		taskFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, t)
}

func (h *handlers) snoozeTask(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req SnoozeTaskRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	t, err := h.d.Tasks.Snooze(c.Request.Context(), id, req.Until)
	if err != nil {
		taskFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, t)
}

func (h *handlers) moveTask(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req MoveTaskRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	t, err := h.d.Tasks.Move(c.Request.Context(), id, req.Status, req.AfterID)
	if err != nil {
		taskFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, t)
}

func (h *handlers) deleteTask(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := h.d.Tasks.Delete(c.Request.Context(), id); err != nil {
		taskFailed(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func factFailed(c *gin.Context, err error) {
	if errors.Is(err, memory.ErrNotFound) {
		fail(c, http.StatusNotFound, "fact not found")
		return
	}
	internal(c, err)
}

func (h *handlers) listFacts(c *gin.Context) {
	var f FactFilter
	if err := c.ShouldBindQuery(&f); err != nil {
		bindFailed(c, err)
		return
	}
	list, err := h.d.Memory.List(c.Request.Context(), memory.Filter{Status: f.Status, Area: f.Area})
	if err != nil {
		internal(c, err)
		return
	}
	c.JSON(http.StatusOK, FactList{Facts: list})
}

func (h *handlers) createFact(c *gin.Context) {
	var req CreateFactRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	f, err := h.d.Memory.Create(c.Request.Context(), memory.New{
		Text: req.Text, Area: req.Area, Status: memory.StatusConfirmed, Source: "owner",
	})
	if err != nil {
		internal(c, err)
		return
	}
	c.JSON(http.StatusCreated, f)
}

func (h *handlers) updateFact(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req UpdateFactRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	f, err := h.d.Memory.Update(c.Request.Context(), id, memory.Patch{Text: req.Text, Area: req.Area})
	if err != nil {
		factFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, f)
}

func (h *handlers) confirmFact(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	f, err := h.d.Memory.Confirm(c.Request.Context(), id)
	if err != nil {
		factFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, f)
}

func (h *handlers) deleteFact(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := h.d.Memory.Delete(c.Request.Context(), id); err != nil {
		factFailed(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *handlers) taskDetail(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	t, items, err := h.d.Tasks.Detail(c.Request.Context(), id)
	if err != nil {
		taskFailed(c, err)
		return
	}
	updates, err := h.d.Activity.ForTask(c.Request.Context(), id, activity.KindTaskUpdated)
	if err != nil {
		internal(c, err)
		return
	}
	c.JSON(http.StatusOK, TaskDetail{Task: t, Context: items, Updates: updates})
}

func (h *handlers) acceptTask(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	t, err := h.d.Tasks.Accept(c.Request.Context(), id)
	if err != nil {
		taskFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, t)
}

func (h *handlers) discardTask(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := h.d.Tasks.Discard(c.Request.Context(), id); err != nil {
		taskFailed(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *handlers) explainDiscard(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req ExplainDiscardRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	if err := h.d.Tasks.Explain(c.Request.Context(), id, req.Reason, req.Note); err != nil {
		if errors.Is(err, tasks.ErrNotFound) {
			fail(c, http.StatusNotFound, "no recent discard of this task")
			return
		}
		internal(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *handlers) listDiscards(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	list, err := h.d.Tasks.Discards(c.Request.Context(), id, tasks.MaxDiscards)
	if err != nil {
		internal(c, err)
		return
	}
	c.JSON(http.StatusOK, DiscardList{Discards: list})
}

func (h *handlers) forgetDiscard(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := h.d.Tasks.Forget(c.Request.Context(), id); err != nil {
		if errors.Is(err, tasks.ErrNotFound) {
			fail(c, http.StatusNotFound, "discard not found")
			return
		}
		internal(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *handlers) reviewSettings(c *gin.Context) {
	at, err := h.d.Tasks.AutoAccept(c.Request.Context())
	if err != nil {
		internal(c, err)
		return
	}
	c.JSON(http.StatusOK, ReviewSettings{AutoAccept: at})
}

func (h *handlers) setReviewSettings(c *gin.Context) {
	var req ReviewSettings
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	if err := h.d.Tasks.SetAutoAccept(c.Request.Context(), req.AutoAccept); err != nil {
		internal(c, err)
		return
	}
	c.JSON(http.StatusOK, req)
}

func (h *handlers) listActivity(c *gin.Context) {
	var q ActivityQuery
	if err := c.ShouldBindQuery(&q); err != nil {
		bindFailed(c, err)
		return
	}
	if q.Limit == 0 {
		q.Limit = 20
	}
	list, err := h.d.Activity.List(c.Request.Context(), q.Limit)
	if err != nil {
		internal(c, err)
		return
	}
	c.JSON(http.StatusOK, ActivityList{Activity: list})
}

func (h *handlers) stats(c *gin.Context) {
	var q StatsQuery
	if err := c.ShouldBindQuery(&q); err != nil {
		bindFailed(c, err)
		return
	}
	if q.Days == 0 {
		q.Days = 14
	}
	out, err := h.d.Activity.Proposals(c.Request.Context(), q.Days, h.d.Location)
	if err != nil {
		internal(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}
