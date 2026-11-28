package httpapi

import "github.com/gin-gonic/gin"

// NewHandler builds the accessibility HTTP adapter.
func NewHandler() *gin.Engine {
	router := gin.New()
	router.GET("/healthz", func(c *gin.Context) {
		c.JSON(200, gin.H{"status": "ok"})
	})
	return router
}
