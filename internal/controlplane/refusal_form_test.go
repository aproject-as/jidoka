package controlplane

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAPlainCallKeepsTheStatusAndTheTextOfItsRefusal(t *testing.T) {
	for status, code := range map[int]string{
		http.StatusUnauthorized:        "unauthenticated",
		http.StatusForbidden:           "permission_denied",
		http.StatusInternalServerError: "internal",
	} {
		for _, call := range []struct{ method, contentType string }{
			{http.MethodPost, "application/json"}, {http.MethodPost, "application/proto"}, {http.MethodPost, ""},
			{http.MethodGet, ""}, {http.MethodPut, "application/grpc"},
		} {
			request, answer := httptest.NewRequest(call.method, "/", nil), httptest.NewRecorder()
			request.Header.Set("Content-Type", call.contentType)
			writeConnectError(answer, request, status, errors.New("the reason"))
			var got map[string]string
			if err := json.Unmarshal(answer.Body.Bytes(), &got); err != nil || len(got) != 2 || got["code"] != code || got["message"] != "the reason" {
				t.Errorf("%s %q is refused with %s, want %q and the reason", call.method, call.contentType, answer.Body, code)
			}
			if answer.Code != status || answer.Header().Get("Content-Type") != "application/json" {
				t.Errorf("%s %q is refused with %d as %q, want %d as JSON", call.method, call.contentType, answer.Code, answer.Header().Get("Content-Type"), status)
			}
		}
	}
}
