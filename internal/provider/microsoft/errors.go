package microsoft

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
)

// SDK messages can contain response bodies or continuation URLs. Keep the
// cause for cancellation and retry decisions, and only print the status.
type requestError struct{ cause error }

func (e requestError) Unwrap() error { return e.cause }

func (e requestError) Error() string {
	switch {
	case errors.Is(e.cause, context.Canceled):
		return context.Canceled.Error()
	case errors.Is(e.cause, context.DeadlineExceeded):
		return context.DeadlineExceeded.Error()
	}
	if auth, ok := errors.AsType[*azidentity.AuthenticationFailedError](e.cause); ok {
		if auth.RawResponse == nil {
			return "Entra authentication failed"
		}
		return fmt.Sprintf("Entra authentication failed (HTTP %d)", auth.RawResponse.StatusCode)
	}
	if status, ok := statusCode(e.cause); ok {
		return fmt.Sprintf("HTTP %d %s", status, http.StatusText(status))
	}
	return "Graph request failed"
}

func statusCode(err error) (int, bool) {
	var apiError interface{ GetStatusCode() int }
	if !errors.As(err, &apiError) {
		return 0, false
	}
	status := apiError.GetStatusCode()
	return status, status != 0
}
