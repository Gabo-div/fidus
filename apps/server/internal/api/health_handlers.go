package api

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

func (h *handlers) healthChecks(c *gin.Context) {
	report, err := h.d.Health.Run(c.Request.Context())
	if err != nil {
		internal(c, err)
		return
	}
	c.JSON(http.StatusOK, report)
}
