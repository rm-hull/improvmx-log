package web

import (
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"

	"github.com/Depado/ginprom"
	"github.com/cockroachdb/errors"
	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	sloggin "github.com/samber/slog-gin"
	healthcheck "github.com/tavsec/gin-healthcheck"
	"github.com/tavsec/gin-healthcheck/checks"
	healthconfig "github.com/tavsec/gin-healthcheck/config"
)

//go:embed templates/*.html static/app.css
var assets embed.FS

func NewServer(db *sql.DB, registry *prometheus.Registry, logger *slog.Logger, version string) (http.Handler, error) {
	if db == nil {
		return nil, errors.New("database is nil")
	}
	if registry == nil {
		return nil, errors.New("metrics registry is nil")
	}
	if logger == nil {
		logger = slog.Default()
	}

	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.Use(gin.CustomRecovery(func(c *gin.Context, recovered any) {
		logger.ErrorContext(c.Request.Context(), "panic recovered", "error", fmt.Sprint(recovered), "path", c.FullPath())
		c.AbortWithStatus(http.StatusInternalServerError)
	}))
	loggingConfig := sloggin.DefaultConfig()
	loggingConfig.Filters = []sloggin.Filter{sloggin.IgnorePath("/healthz", "/metrics")}
	loggingConfig.WithClientIP = false
	loggingConfig.WithRequestID = false
	engine.Use(sloggin.NewWithConfig(logger, loggingConfig))
	httpMetrics := ginprom.New(
		ginprom.Registry(registry),
		ginprom.Namespace("improvmx"),
		ginprom.Path("/metrics"),
		ginprom.Ignore("/metrics"),
		ginprom.RequestCounterMetricName("http_requests_total"),
		ginprom.RequestDurationMetricName("http_request_duration_seconds"),
		ginprom.RequestSizeMetricName("http_request_size_bytes"),
		ginprom.ResponseSizeMetricName("http_response_size_bytes"),
	)
	engine.Use(httpMetrics.Instrument())
	httpMetrics.Use(engine)
	engine.Group("/api/v1")
	engine.LoadHTMLFS(http.FS(assets), "templates/*.html")
	staticFiles, err := fs.Sub(assets, "static")
	if err != nil {
		return nil, errors.Wrap(err, "open embedded static files")
	}
	engine.StaticFS("/static", http.FS(staticFiles))
	engine.GET("/", func(c *gin.Context) {
		c.HTML(http.StatusOK, "index.html", gin.H{"Version": version})
	})
	healthConfig := healthconfig.DefaultConfig()
	healthConfig.HealthPath = "/healthz"
	healthConfig.Method = http.MethodGet
	if err := healthcheck.New(engine, healthConfig, []checks.Check{checks.SqlCheck{Sql: db}}); err != nil {
		return nil, errors.Wrap(err, "register health check")
	}
	return engine, nil
}
