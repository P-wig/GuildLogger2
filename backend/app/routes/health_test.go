package routes

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/P-wig/GuildLogger2/backend/app/scheduler"
)

type fakeJobs []scheduler.JobStatus

func (f fakeJobs) Status() []scheduler.JobStatus { return f }

func get(e *echo.Echo, path string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

func TestHealthReportsStaleJobsWithoutErrorText(t *testing.T) {
	now := time.Now().UTC()
	e := echo.New()
	RegisterHealth(e, fakeJobs{
		{Name: "fresh", Interval: time.Minute, LastRunAt: now, LastError: "secret detail"},
		{Name: "stuck", Interval: time.Minute, LastRunAt: now.Add(-10 * time.Minute)},
		{Name: "starting", Interval: time.Minute},
	})

	rec := get(e, "/api/health", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 even when degraded", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "secret detail") {
		t.Fatal("public health leaked a job error")
	}
	var body struct {
		Status string `json:"status"`
		Jobs   []struct {
			Name string `json:"name"`
			OK   bool   `json:"ok"`
		} `json:"jobs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Status != "degraded" || len(body.Jobs) != 3 || !body.Jobs[0].OK || body.Jobs[1].OK || body.Jobs[2].OK {
		t.Fatalf("body = %s", rec.Body.String())
	}
}

func TestHealthIsHealthyWhenEveryJobIsFresh(t *testing.T) {
	e := echo.New()
	RegisterHealth(e, fakeJobs{{Name: "a", Interval: time.Minute, LastRunAt: time.Now().UTC()}})
	if !strings.Contains(get(e, "/api/health", nil).Body.String(), `"status":"healthy"`) {
		t.Fatal("expected healthy")
	}
}

func TestOpsJobsRequireTheToken(t *testing.T) {
	jobs := fakeJobs{{Name: "member-sync", Interval: 15 * time.Minute, LastRunAt: time.Now().UTC(), LastError: "guild 1: boom"}}

	t.Run("unset token rejects everything, even an empty header", func(t *testing.T) {
		e := echo.New()
		RegisterOps(e, jobs, "")
		for _, h := range []map[string]string{nil, {opsTokenHeader: ""}, {opsTokenHeader: "x"}} {
			if rec := get(e, "/api/internal/jobs", h); rec.Code != http.StatusUnauthorized {
				t.Fatalf("headers %v: status = %d", h, rec.Code)
			}
		}
	})

	t.Run("wrong token", func(t *testing.T) {
		e := echo.New()
		RegisterOps(e, jobs, "s3cret")
		if rec := get(e, "/api/internal/jobs", map[string]string{opsTokenHeader: "nope"}); rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d", rec.Code)
		}
	})

	t.Run("right token returns detail", func(t *testing.T) {
		e := echo.New()
		RegisterOps(e, jobs, "s3cret")
		rec := get(e, "/api/internal/jobs", map[string]string{opsTokenHeader: "s3cret"})
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "guild 1: boom") || !strings.Contains(rec.Body.String(), `"intervalSeconds":900`) {
			t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
		}
	})
}
