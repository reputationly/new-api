package controller

import (
	"errors"
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/types"
	"github.com/stretchr/testify/require"
)

func TestRetryAPIErrorAfterReconcile(t *testing.T) {
	upstream := types.NewErrorWithStatusCode(errors.New("upstream temporarily unavailable"), types.ErrorCodeBadResponseStatusCode, http.StatusTooManyRequests)
	insufficient := types.NewErrorWithStatusCode(errors.New("用户额度不足"), types.ErrorCodeInsufficientUserQuota, http.StatusForbidden)
	refundFailed := types.NewErrorWithStatusCode(errors.New("退还旧预扣失败"), types.ErrorCodeUpdateDataError, http.StatusInternalServerError)

	require.Same(t, upstream, retryAPIErrorAfterReconcile(upstream, insufficient),
		"只有积分、普通渠道钱包不足时，保留可重试的上游错误而不是 403")
	require.Same(t, insufficient, retryAPIErrorAfterReconcile(nil, insufficient),
		"没有上一次错误时仍返回重定错误")
	require.Same(t, refundFailed, retryAPIErrorAfterReconcile(upstream, refundFailed),
		"非额度类的重定失败不能掩盖")
	require.Same(t, upstream, retryAPIErrorAfterReconcile(upstream, nil))
}

func TestRetryTaskErrorAfterReconcile(t *testing.T) {
	upstream := &dto.TaskError{Code: "upstream_429", Message: "rate limited", StatusCode: http.StatusTooManyRequests}
	insufficient := types.NewErrorWithStatusCode(errors.New("用户额度不足"), types.ErrorCodeInsufficientUserQuota, http.StatusForbidden)
	refundFailed := types.NewErrorWithStatusCode(errors.New("退还旧预扣失败"), types.ErrorCodeUpdateDataError, http.StatusInternalServerError)

	require.Same(t, upstream, retryTaskErrorAfterReconcile(upstream, insufficient),
		"任务重试同样保留上一次上游错误")
	require.Same(t, upstream, retryTaskErrorAfterReconcile(upstream, nil))

	replaced := retryTaskErrorAfterReconcile(upstream, refundFailed)
	require.NotNil(t, replaced)
	require.NotSame(t, upstream, replaced)
	require.Equal(t, string(refundFailed.GetErrorCode()), replaced.Code)
	require.Equal(t, http.StatusInternalServerError, replaced.StatusCode)
}
