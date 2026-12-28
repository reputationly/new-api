package controller

import (
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"
)

// retryAPIErrorAfterReconcile 决定重试换渠道、重定资金失败时返回哪个错误。
//
// 积分渠道临时失败后切到普通渠道，若用户只有积分、没有钱包/授信余额，重定会返回
// 「用户额度不足」。这不是本次请求缺少资金，而是积分不能用于刚选中的普通渠道；
// 返回 403 会误导用户充值，并让本可自动重试的客户端停止重试。保留上一次上游错误，
// 重定失败原因由调用方写日志。
func retryAPIErrorAfterReconcile(previous, reconcileErr *types.NewAPIError) *types.NewAPIError {
	if reconcileErr == nil {
		return previous
	}
	if previous != nil && reconcileErr.GetErrorCode() == types.ErrorCodeInsufficientUserQuota {
		return previous
	}
	return reconcileErr
}

// retryTaskErrorAfterReconcile 是 retryAPIErrorAfterReconcile 的任务错误版本。
func retryTaskErrorAfterReconcile(previous *dto.TaskError, reconcileErr *types.NewAPIError) *dto.TaskError {
	if reconcileErr == nil {
		return previous
	}
	if previous != nil && reconcileErr.GetErrorCode() == types.ErrorCodeInsufficientUserQuota {
		return previous
	}
	return service.TaskErrorFromAPIError(reconcileErr)
}
