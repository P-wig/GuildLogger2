// backend/app/routes/health.go
package routes

import (
	"crypto/subtle"
	"net/http"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/P-wig/GuildLogger2/backend/app/scheduler"
)

const opsTokenHeader = "X-Ops-Token"

type jobStatusSource interface {
	Status() []scheduler.JobStatus
}

func lastRunPtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// RegisterHealth exposes liveness. The job summary is public, so it carries no error text:
// only whether each job has run recently. A stale job reports "degraded" but stays HTTP 200,
// because a host health check restarting the app over a transient blip would do more harm.
func RegisterHealth(e *echo.Echo, jobs jobStatusSource) {
	type publicJob struct {
		Name      string     `json:"name"`
		LastRunAt *time.Time `json:"lastRunAt"`
		OK        bool       `json:"ok"`
	}
	e.GET("/api/health", func(c echo.Context) error {
		now := time.Now().UTC()
		status := "healthy"
		out := []publicJob{}
		for _, j := range jobs.Status() {
			ok := !j.Stale(now)
			if !ok {
				status = "degraded"
			}
			out = append(out, publicJob{Name: j.Name, LastRunAt: lastRunPtr(j.LastRunAt), OK: ok})
		}
		return c.JSON(http.StatusOK, map[string]interface{}{"status": status, "jobs": out})
	})
}

// RegisterOps exposes full job detail, including last error text, behind a shared secret.
// An empty opsToken rejects every request, so the endpoint is closed unless it is configured.
func RegisterOps(e *echo.Echo, jobs jobStatusSource, opsToken string) {
	type opsJob struct {
		Name            string     `json:"name"`
		IntervalSeconds int        `json:"intervalSeconds"`
		LastRunAt       *time.Time `json:"lastRunAt"`
		LastError       string     `json:"lastError"`
		Stale           bool       `json:"stale"`
	}
	e.GET("/api/internal/jobs", func(c echo.Context) error {
		got := c.Request().Header.Get(opsTokenHeader)
		if opsToken == "" || subtle.ConstantTimeCompare([]byte(got), []byte(opsToken)) != 1 {
			return c.JSON(http.StatusUnauthorized, map[string]interface{}{"ok": false, "error": "unauthorized"})
		}
		now := time.Now().UTC()
		out := []opsJob{}
		for _, j := range jobs.Status() {
			out = append(out, opsJob{
				Name:            j.Name,
				IntervalSeconds: int(j.Interval / time.Second),
				LastRunAt:       lastRunPtr(j.LastRunAt),
				LastError:       j.LastError,
				Stale:           j.Stale(now),
			})
		}
		return c.JSON(http.StatusOK, map[string]interface{}{"ok": true, "jobs": out})
	})
}
