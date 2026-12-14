package api

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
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

// clientIdentity names who is signing in. Only a request from loopback came through tailscale serve,
// so only then are its identity and forwarding headers trusted.
func clientIdentity(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if addr, err := netip.ParseAddr(host); err != nil || !addr.Unmap().IsLoopback() {
		return host
	}
	if user := strings.TrimSpace(r.Header.Get("Tailscale-User-Login")); user != "" {
		return user
	}
	first, _, _ := strings.Cut(r.Header.Get("X-Forwarded-For"), ",")
	if addr, err := netip.ParseAddr(strings.TrimSpace(first)); err == nil {
		return addr.String()
	}
	return host
}

func rateLimit(l *auth.Limiter) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !l.Allow(clientIdentity(c.Request)) {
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
		Title: req.Title, Notes: req.Notes, Status: req.Status, Area: req.Area, Priority: req.Priority, Due: req.Due,
	})
	if err != nil {
		internal(c, err)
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
	t, err := h.d.Tasks.Update(c.Request.Context(), id, p)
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
