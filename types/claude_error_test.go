package types

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestToClaudeErrorTypeMapping(t *testing.T) {
	tests := []struct {
		name        string
		openAIError OpenAIError
		statusCode  int
		wantType    string
	}{
		{name: "server error falls back by status", openAIError: OpenAIError{Type: "server_error", Message: "server failed"}, statusCode: 500, wantType: "api_error"},
		{name: "numeric code does not become claude type", openAIError: OpenAIError{Code: 429, Message: "too many requests"}, statusCode: 429, wantType: "rate_limit_error"},
		{name: "model not found falls back by status", openAIError: OpenAIError{Code: "model_not_found", Message: "model missing"}, statusCode: 404, wantType: "not_found_error"},
		{name: "valid overloaded type is preserved", openAIError: OpenAIError{Type: "overloaded_error", Message: "upstream overloaded"}, statusCode: 500, wantType: "overloaded_error"},
		{name: "valid api type is preserved", openAIError: OpenAIError{Type: "api_error", Message: "upstream api failed"}, statusCode: 500, wantType: "api_error"},
		{name: "status 400", openAIError: OpenAIError{Message: "bad request"}, statusCode: 400, wantType: "invalid_request_error"},
		{name: "status 401", openAIError: OpenAIError{Message: "unauthorized"}, statusCode: 401, wantType: "authentication_error"},
		{name: "status 402", openAIError: OpenAIError{Message: "billing required"}, statusCode: 402, wantType: "billing_error"},
		{name: "status 403", openAIError: OpenAIError{Message: "forbidden"}, statusCode: 403, wantType: "permission_error"},
		{name: "status 409", openAIError: OpenAIError{Message: "conflict"}, statusCode: 409, wantType: "conflict_error"},
		{name: "status 413", openAIError: OpenAIError{Message: "too large"}, statusCode: 413, wantType: "request_too_large"},
		{name: "status 504", openAIError: OpenAIError{Message: "timeout"}, statusCode: 504, wantType: "timeout_error"},
		{name: "status 529", openAIError: OpenAIError{Message: "overloaded"}, statusCode: 529, wantType: "overloaded_error"},
		{name: "status 418", openAIError: OpenAIError{Message: "teapot"}, statusCode: 418, wantType: "invalid_request_error"},
		{name: "status 503", openAIError: OpenAIError{Message: "unavailable"}, statusCode: 503, wantType: "api_error"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			apiErr := WithOpenAIError(test.openAIError, test.statusCode)
			claudeErr := apiErr.ToClaudeError()
			require.Equal(t, test.wantType, claudeErr.Type)
			require.Contains(t, claudeErr.Message, test.openAIError.Message)
		})
	}
}

func TestToClaudeErrorClaudeRelayErrorAssertionFailure(t *testing.T) {
	apiErr := &NewAPIError{
		Err:        errors.New("claude transport failed"),
		RelayError: "not a claude error",
		errorType:  ErrorTypeClaudeError,
		StatusCode: 500,
	}

	claudeErr := apiErr.ToClaudeError()
	require.Equal(t, "api_error", claudeErr.Type)
	require.NotEmpty(t, claudeErr.Message)
}

func TestToClaudeErrorKeepsValidClaudeErrorType(t *testing.T) {
	apiErr := WithClaudeError(ClaudeError{Type: "overloaded_error", Message: "mock overloaded"}, 500)

	claudeErr := apiErr.ToClaudeError()
	require.Equal(t, "overloaded_error", claudeErr.Type)
	require.Equal(t, "mock overloaded", claudeErr.Message)
}
