package types

// OutputModerationResult 产物审核的结论。
//
// Blocked 与 Unavailable 互斥：
//   - Blocked：判定违规或 OBS 准入被拒，按内容拦截处理（不退款）；
//   - Unavailable：我方无法完成审核（OBS 签名失败、审核节点异常等），
//     按基础设施失败处理（同步 503/异步失败退款），不能伪装成内容违规。
type OutputModerationResult struct {
	Blocked     bool
	Unavailable bool
	Reason      string
}
