package controller

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestShouldRetryStopsAfterResponseBodyWritten(t *testing.T) {
	gin.SetMode(gin.TestMode)
	newErr := func() *types.NewAPIError {
		return types.WithClaudeError(types.ClaudeError{Type: "overloaded_error", Message: "x"}, 500)
	}

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest("POST", "/v1/messages", nil)
	require.True(t, shouldRetry(c, newErr(), 1))

	recorderWritten := httptest.NewRecorder()
	cWritten, _ := gin.CreateTestContext(recorderWritten)
	cWritten.Request = httptest.NewRequest("POST", "/v1/messages", nil)
	_, err := cWritten.Writer.WriteString("data: x\n\n")
	require.NoError(t, err)
	require.False(t, shouldRetry(cWritten, newErr(), 1))
}

func TestShouldRetryAllowsRetryAfterOnlyPing(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest("POST", "/v1/messages", nil)

	require.NoError(t, helper.PingData(c))
	newErr := types.WithClaudeError(types.ClaudeError{Type: "overloaded_error", Message: "x"}, 500)
	require.True(t, shouldRetry(c, newErr, 1))
}

func TestWriteRelayError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	newErr := func() *types.NewAPIError {
		return types.WithClaudeError(types.ClaudeError{Type: "overloaded_error", Message: "x"}, 500)
	}
	newContext := func() (*gin.Context, *httptest.ResponseRecorder) {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest("POST", "/v1/messages", nil)
		return c, recorder
	}

	t.Run("unwritten claude non-stream uses json error", func(t *testing.T) {
		c, recorder := newContext()
		err := newErr()
		writeRelayError(c, types.RelayFormatClaude, nil, false, err)
		require.Equal(t, err.StatusCode, recorder.Code)
		var body map[string]any
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &body))
		require.Equal(t, "error", body["type"])
		require.Contains(t, body, "error")
	})

	t.Run("written non-stream openai writes nothing", func(t *testing.T) {
		c, recorder := newContext()
		_, err := c.Writer.WriteString(`{"ok":true}`)
		require.NoError(t, err)
		writeRelayError(c, types.RelayFormatOpenAI, nil, false, newErr())
		require.Equal(t, `{"ok":true}`, recorder.Body.String())
	})

	t.Run("written claude stream writes sse error", func(t *testing.T) {
		c, recorder := newContext()
		require.NoError(t, helper.StringData(c, `{"ok":true}`))
		writeRelayError(c, types.RelayFormatClaude, nil, true, newErr())
		body := recorder.Body.String()
		require.Contains(t, body, "event: error")
		require.Contains(t, body, `data: {"type":"error","error":{"type":"overloaded_error","message":"x"}}`)
	})

	t.Run("written openai stream writes error then done", func(t *testing.T) {
		c, recorder := newContext()
		require.NoError(t, helper.StringData(c, `{"ok":true}`))
		writeRelayError(c, types.RelayFormatOpenAI, nil, true, newErr())
		body := recorder.Body.String()
		errorIndex := strings.Index(body, `data: {"error":{"message":"x","type":"overloaded_error","param":"","code":"overloaded_error"}}`)
		doneIndex := strings.Index(body, "data: [DONE]")
		require.GreaterOrEqual(t, errorIndex, 0, body)
		require.Greater(t, doneIndex, errorIndex, body)
		require.True(t, strings.HasSuffix(body, "data: [DONE]\n\n"), body)
	})
}
