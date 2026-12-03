package controller

import (
	"net/http/httptest"
	"testing"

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
