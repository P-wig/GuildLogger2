package routes

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/labstack/echo/v4"
)

// apiError is a denial or failure that a helper returns instead of writing the response itself.
// Returning it makes the handler stop; the old pattern of returning c.JSON(...) from a helper
// yields nil when the write succeeds, which let handlers carry on after a 401/403/404.
type apiError struct {
	status int
	body   map[string]interface{}
}

func (e *apiError) Error() string { return fmt.Sprint(e.body["error"]) }

// apiErr returns error (not *apiError) so a caller can never hold a typed-nil that looks like success.
func apiErr(status int, message string) error {
	return &apiError{status: status, body: map[string]interface{}{"ok": false, "error": message}}
}

func apiErrWith(status int, body map[string]interface{}) error {
	return &apiError{status: status, body: body}
}

// IsClientError reports whether err is an apiError below 500, a normal outcome to log quietly.
func IsClientError(err error) bool {
	var ae *apiError
	return errors.As(err, &ae) && ae.status < http.StatusInternalServerError
}

// HTTPErrorHandler renders apiError as the API's {"ok":false,"error":...} JSON and defers to
// Echo's default handler for everything else.
func HTTPErrorHandler(e *echo.Echo) echo.HTTPErrorHandler {
	fallback := e.DefaultHTTPErrorHandler
	return func(err error, c echo.Context) {
		var ae *apiError
		if !errors.As(err, &ae) {
			fallback(err, c)
			return
		}
		if c.Response().Committed {
			return
		}
		if jsonErr := c.JSON(ae.status, ae.body); jsonErr != nil {
			c.Logger().Errorf("write error response: %v", jsonErr)
		}
	}
}
