package controller

import (
	"context"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

// UpdateTaskBulk 薄入口，实际轮询逻辑在 service 层
func UpdateTaskBulk() {
	service.TaskPollingLoop()
}

func GetAllTask(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)

	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	// 解析其他查询参数
	queryParams := model.SyncTaskQueryParams{
		Platform:       constant.TaskPlatform(c.Query("platform")),
		TaskID:         c.Query("task_id"),
		Status:         c.Query("status"),
		Action:         c.Query("action"),
		StartTimestamp: startTimestamp,
		EndTimestamp:   endTimestamp,
		ChannelID:      c.Query("channel_id"),
	}

	items := model.TaskGetAllTasks(pageInfo.GetStartIdx(), pageInfo.GetPageSize(), queryParams)
	total := model.TaskCountAllTasks(queryParams)
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(tasksToDto(items, true))
	common.ApiSuccess(c, pageInfo)
}

func GetUserTask(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)

	scope, err := resolveSelfDataScope(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)

	// 子账户无绑定 key → 返回空，不查库。
	if scope.emptyForSubAccount() {
		pageInfo.SetTotal(0)
		pageInfo.SetItems(tasksToDto(nil, false))
		common.ApiSuccess(c, pageInfo)
		return
	}

	queryParams := model.SyncTaskQueryParams{
		Platform:       constant.TaskPlatform(c.Query("platform")),
		TaskID:         c.Query("task_id"),
		Status:         c.Query("status"),
		Action:         c.Query("action"),
		StartTimestamp: startTimestamp,
		EndTimestamp:   endTimestamp,
		TokenIds:       scope.tokenIds, // 子账户限定绑定 token；普通用户为 nil 不过滤
	}

	items := model.TaskGetAllUserTask(scope.userId, pageInfo.GetStartIdx(), pageInfo.GetPageSize(), queryParams)
	total := model.TaskCountAllUserTask(scope.userId, queryParams)
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(tasksToDto(items, false))
	common.ApiSuccess(c, pageInfo)
}

func tasksToDto(tasks []*model.Task, fillUser bool) []*dto.TaskDto {
	var userIdMap map[int]*model.UserBase
	if fillUser {
		userIdMap = make(map[int]*model.UserBase)
		userIds := types.NewSet[int]()
		for _, task := range tasks {
			userIds.Add(task.UserId)
		}
		for _, userId := range userIds.Items() {
			cacheUser, err := model.GetUserCache(userId)
			if err == nil {
				userIdMap[userId] = cacheUser
			}
		}
	}
	result := make([]*dto.TaskDto, len(tasks))
	for i, task := range tasks {
		if fillUser {
			if user, ok := userIdMap[task.UserId]; ok {
				task.Username = user.Username
			}
		}
		result[i] = taskToLogDto(task)
	}
	return result
}

// taskToLogDto 日志列表的一行。
//
// 推进到超分段的聚合父任务,在日志里代表的是**生成段**:进度视为完成,下载的是生成段成品
// (Stage1ResultURL)。它的整体进度与整体成片不在这里出现 —— 对外的整体视图由 /v1/videos
// 的回显链路给出,这里不动它。超分子任务那一行照常显示自己的进度与成片。
func taskToLogDto(task *model.Task) *dto.TaskDto {
	d := relay.TaskModel2Dto(task)
	applyTaskLogPrompt(d, task)
	agg := task.PrivateData.Aggregate
	if !agg.AdvancedPastStage1() {
		return d
	}
	d.Status = string(model.TaskStatusSuccess)
	d.Progress = taskcommon.ProgressComplete
	// 整体任务的失败原因与成片不属于生成段:不带过来,也不能让 GetResultURL 的 FailReason
	// 兜底把它当成生成段的地址。
	d.FailReason = ""
	d.ResultURL = ""
	if agg.Stage1ResultURL != "" {
		d.ResultURL = service.ResolveResultURL(context.Background(), agg.Stage1ResultURL)
	}
	return d
}

// applyTaskLogPrompt 把提示词补到任务日志行上。
//
// 普通任务用提交时存进 Properties.Prompt 的实际提示词（同步图片在
// relay.buildSyncImageTask 里补、异步任务在 controller.RelayTask 里补）。
// 聚合模型会先把用户原文增强成实际下发的提示词：两者都在 PrivateData.Aggregate
// 里，优先取它们——老聚合任务从没写过 Properties.Prompt 也能回显，用户原文也
// 不会因为 Properties 里只存了增强后的版本而丢失。
func applyTaskLogPrompt(d *dto.TaskDto, task *model.Task) {
	prompt := task.Properties.Prompt
	generationPrompt := prompt
	if agg := task.PrivateData.Aggregate; agg != nil {
		if agg.OriginalPrompt != "" {
			prompt = agg.OriginalPrompt
		}
		if agg.EnhancedPrompt != "" {
			generationPrompt = agg.EnhancedPrompt
		}
	}
	d.Prompt = prompt
	d.GenerationPrompt = generationPrompt
}
