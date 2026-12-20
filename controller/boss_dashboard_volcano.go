package controller

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	bossdashboard "github.com/QuantumNous/new-api/service/bossdashboard"
	"github.com/gin-gonic/gin"
)

type bossVolcanoAccountView struct {
	Id                int    `json:"id"`
	Name              string `json:"name"`
	AccountId         string `json:"account_id"`
	Enabled           bool   `json:"enabled"`
	IdentityPending   bool   `json:"identity_pending"`
	AccessKeyIdMasked string `json:"access_key_id_masked"`
	HasSecret         bool   `json:"has_secret"`
	UsageSyncedAt     int64  `json:"usage_synced_at"`
	BillSyncedAt      int64  `json:"bill_synced_at"`
	LastSyncError     string `json:"last_sync_error"`
}

func maskBossSecret(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if len(s) <= 8 {
		return "****"
	}
	return s[:4] + "****" + s[len(s)-4:]
}

func bossVolcanoAccountToView(account *model.BossVolcanoAccount) bossVolcanoAccountView {
	return bossVolcanoAccountView{
		Id:                account.Id,
		Name:              account.Name,
		AccountId:         account.AccountIdValue(),
		Enabled:           account.Enabled,
		IdentityPending:   account.IdentityPending,
		AccessKeyIdMasked: maskBossSecret(account.AccessKeyId),
		HasSecret:         account.SecretAccessKey != "",
		UsageSyncedAt:     account.UsageSyncedAt,
		BillSyncedAt:      account.BillSyncedAt,
		LastSyncError:     account.LastSyncError,
	}
}

func ListBossVolcanoAccounts(c *gin.Context) {
	accounts, err := model.ListBossVolcanoAccounts()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	views := make([]bossVolcanoAccountView, 0, len(accounts))
	for i := range accounts {
		views = append(views, bossVolcanoAccountToView(&accounts[i]))
	}
	common.ApiSuccess(c, gin.H{"accounts": views})
}

type bossVolcanoAccountCreateRequest struct {
	Name            string `json:"name"`
	AccessKeyId     string `json:"access_key_id"`
	SecretAccessKey string `json:"secret_access_key"`
	Enabled         *bool  `json:"enabled"`
}

func CreateBossVolcanoAccount(c *gin.Context) {
	var req bossVolcanoAccountCreateRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorMsg(c, "请求体不是合法的 JSON")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.AccessKeyId = strings.TrimSpace(req.AccessKeyId)
	req.SecretAccessKey = strings.TrimSpace(req.SecretAccessKey)
	if req.Name == "" {
		common.ApiErrorMsg(c, "账户名称不能为空")
		return
	}
	if req.AccessKeyId == "" || req.SecretAccessKey == "" {
		common.ApiErrorMsg(c, "AccessKey ID 和 Secret Access Key 都不能为空")
		return
	}
	encrypted, err := common.EncryptBossVolcanoSecret(req.SecretAccessKey)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	account := &model.BossVolcanoAccount{
		Name:            req.Name,
		AccessKeyId:     req.AccessKeyId,
		SecretAccessKey: encrypted,
		Enabled:         enabled,
	}
	if err := model.CreateBossVolcanoAccount(account); err != nil {
		common.ApiError(c, err)
		return
	}
	model.RecordLog(c.GetInt("id"), model.LogTypeManage, fmt.Sprintf("新增火山账户 %s", account.Name))
	common.ApiSuccess(c, bossVolcanoAccountToView(account))
}

type bossVolcanoAccountUpdateRequest struct {
	Name            *string `json:"name"`
	AccessKeyId     *string `json:"access_key_id"`
	SecretAccessKey *string `json:"secret_access_key"`
	Enabled         *bool   `json:"enabled"`
}

func parseBossVolcanoAccountId(c *gin.Context) (int, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorMsg(c, "火山账户 id 非法")
		return 0, false
	}
	return id, true
}

func UpdateBossVolcanoAccount(c *gin.Context) {
	id, ok := parseBossVolcanoAccountId(c)
	if !ok {
		return
	}
	account, err := model.GetBossVolcanoAccount(id)
	if err != nil {
		common.ApiErrorMsg(c, "火山账户不存在")
		return
	}
	var req bossVolcanoAccountUpdateRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorMsg(c, "请求体不是合法的 JSON")
		return
	}
	updates := make(map[string]any)
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			common.ApiErrorMsg(c, "账户名称不能为空")
			return
		}
		updates["name"] = name
	}
	credentialsChanged := false
	if req.AccessKeyId != nil {
		ak := strings.TrimSpace(*req.AccessKeyId)
		if ak != "" && ak != account.AccessKeyId {
			updates["access_key_id"] = ak
			credentialsChanged = true
		}
	}
	if req.SecretAccessKey != nil {
		sk := strings.TrimSpace(*req.SecretAccessKey)
		if sk != "" {
			encrypted, err := common.EncryptBossVolcanoSecret(sk)
			if err != nil {
				common.ApiError(c, err)
				return
			}
			updates["secret_access_key"] = encrypted
			credentialsChanged = true
		}
	}
	if credentialsChanged {
		updates["identity_pending"] = true
	}
	if req.Enabled != nil {
		updates["enabled"] = *req.Enabled
	}
	if len(updates) > 0 {
		var err error
		if credentialsChanged {
			err = model.UpdateBossVolcanoAccountCredentials(id, updates)
		} else {
			err = model.UpdateBossVolcanoAccount(id, updates)
		}
		if err != nil {
			common.ApiError(c, err)
			return
		}
	}
	if updated, err := model.GetBossVolcanoAccount(id); err == nil {
		account = updated
	}
	model.RecordLog(c.GetInt("id"), model.LogTypeManage, fmt.Sprintf("更新火山账户 %s（id=%d）", account.Name, id))
	common.ApiSuccess(c, bossVolcanoAccountToView(account))
}

func DeleteBossVolcanoAccount(c *gin.Context) {
	id, ok := parseBossVolcanoAccountId(c)
	if !ok {
		return
	}
	account, err := model.GetBossVolcanoAccount(id)
	if err != nil {
		common.ApiErrorMsg(c, "火山账户不存在")
		return
	}
	if err := model.DeleteBossVolcanoAccount(id); err != nil {
		common.ApiError(c, err)
		return
	}
	model.RecordLog(c.GetInt("id"), model.LogTypeManage, fmt.Sprintf("删除火山账户 %s（id=%d）", account.Name, id))
	common.ApiSuccess(c, gin.H{"id": id})
}

func bossVolcanoSyncRange() (startDate, endDate string) {
	now := time.Now().In(time.FixedZone("Asia/Shanghai", 8*3600))
	endDate = now.Format("2006-01-02")
	startDate = now.AddDate(0, 0, -(model.BossDashboardMaxRangeDays - 1)).Format("2006-01-02")
	return
}

// 测试里替换成指向模拟服务的 client；生产始终走火山官方地址。
var newBossVolcanoClient = func(accessKeyId, secretAccessKey string) *bossdashboard.VolcClient {
	return bossdashboard.NewVolcClient(accessKeyId, secretAccessKey)
}

var bossVolcanoAccountSyncLocks sync.Map

func lockBossVolcanoAccountSync(id int) func() {
	value, _ := bossVolcanoAccountSyncLocks.LoadOrStore(id, &sync.Mutex{})
	lock := value.(*sync.Mutex)
	lock.Lock()
	return lock.Unlock
}

func trimBossVolcanoSyncError(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	if len(msg) > 1000 {
		msg = msg[:1000] + "…"
	}
	return msg
}

// syncBossVolcanoAccount 拉取一个火山账户最近 92 天的方舟用量和方舟账单。
// 账户身份来自上游返回的官方 AccountID，而不是用户手填值；本地凭证一旦更新，
// 必须先通过用量接口重新确认归属，确认前不会写入任何快照。
// 身份确认后，两边仍独立成功/失败：用量成功就落用量，金额失败只写错误信息，
// 不能用空数据覆盖之前已拿到的金额。
func syncBossVolcanoAccount(ctx context.Context, account *model.BossVolcanoAccount) error {
	unlock := lockBossVolcanoAccountSync(account.Id)
	defer unlock()

	// 账户可能是在等锁期间被编辑或删除；必须在拿到锁之后重新读取，
	// 后面的所有写入都携带 credentialVersion 做数据库条件更新。
	fresh, err := model.GetBossVolcanoAccount(account.Id)
	if err != nil {
		return fmt.Errorf("火山账户不存在或已被删除")
	}
	account = fresh
	credentialVersion := account.CredentialVersion
	setSyncError := func(err error) {
		_ = model.SetBossVolcanoSyncErrorForVersion(account.Id, credentialVersion, trimBossVolcanoSyncError(err))
	}

	startDate, endDate := bossVolcanoSyncRange()
	secret, err := common.DecryptBossVolcanoSecret(account.SecretAccessKey)
	if err != nil {
		msg := "无法解密该账户的 Secret Access Key，请检查 BOSS_DASHBOARD_ENCRYPT_KEY 或重新填写 SK"
		_ = model.SetBossVolcanoSyncErrorForVersion(account.Id, credentialVersion, msg)
		return errors.New(msg)
	}
	client := newBossVolcanoClient(account.AccessKeyId, secret)
	var errs []error

	identityVerified := account.AccountIdValue() != "" && !account.IdentityPending
	usageDays, accountId, usageErr := client.GetInferenceUsage(ctx, startDate, endDate)
	if usageErr != nil {
		errs = append(errs, fmt.Errorf("Token 用量：%w", usageErr))
	} else if accountId != "" && account.AccountIdValue() != "" && accountId != account.AccountIdValue() {
		usageErr = fmt.Errorf(
			"当前凭证返回的火山 AccountID 为 %s，与原绑定账号 %s 不一致；为保护历史快照本次未写入，请确认凭证或删除账户后重新添加",
			accountId, account.AccountIdValue())
		errs = append(errs, fmt.Errorf("Token 用量：%w", usageErr))
		identityVerified = false
	} else if accountId != "" && account.AccountIdValue() == "" {
		if err := model.BindBossVolcanoAccountIdentity(account.Id, accountId, credentialVersion); err != nil {
			usageErr = err
			errs = append(errs, fmt.Errorf("确认火山账户身份：%w", err))
			identityVerified = false
		} else {
			account.AccountId = &accountId
			account.IdentityPending = false
			identityVerified = true
		}
	} else if accountId != "" && account.IdentityPending {
		if err := model.ConfirmBossVolcanoAccountIdentity(account.Id, credentialVersion); err != nil {
			usageErr = fmt.Errorf("更新火山账户身份验证状态：%w", err)
			errs = append(errs, usageErr)
			identityVerified = false
		} else {
			account.IdentityPending = false
			identityVerified = true
		}
	} else if accountId == "" && !identityVerified {
		usageErr = errors.New("无法确认火山账户身份：返回的用量数据没有 AccountID；为保护历史快照本次未写入")
		errs = append(errs, usageErr)
	}

	if usageErr == nil {
		rows := make([]model.BossVolcanoUsageDaily, 0, len(usageDays))
		for i := range usageDays {
			d := usageDays[i]
			rows = append(rows, model.BossVolcanoUsageDaily{
				StatDate:     d.StatDate,
				InputTokens:  d.InputTokens,
				OutputTokens: d.OutputTokens,
				TotalTokens:  d.TotalTokens,
				RequestCount: d.RequestCount,
			})
		}
		if err := model.ReplaceBossVolcanoUsageForSync(account.Id, credentialVersion, startDate, endDate, rows); err != nil {
			errs = append(errs, fmt.Errorf("保存 Token 用量：%w", err))
			if errors.Is(err, model.ErrBossVolcanoAccountChanged) {
				joined := errors.Join(errs...)
				setSyncError(joined)
				return joined
			}
		}
	}

	if !identityVerified {
		if usageErr != nil {
			errs = append(errs, errors.New("火山账户身份尚未验证，本次未同步账单"))
		}
		joined := errors.Join(errs...)
		setSyncError(joined)
		return joined
	}

	billDays, billErr := client.GetArkBillDetail(ctx, startDate, endDate)
	if billErr != nil {
		errs = append(errs, fmt.Errorf("方舟金额：%w", billErr))
	} else {
		rows := make([]model.BossVolcanoBillDaily, 0, len(billDays))
		for i := range billDays {
			d := billDays[i]
			rows = append(rows, model.BossVolcanoBillDaily{StatDate: d.StatDate, AmountMicros: d.AmountMicros})
		}
		if err := model.ReplaceBossVolcanoBillForSync(account.Id, credentialVersion, startDate, endDate, rows); err != nil {
			errs = append(errs, fmt.Errorf("保存方舟金额：%w", err))
		}
	}

	if len(errs) > 0 {
		joined := errors.Join(errs...)
		setSyncError(joined)
		return joined
	}
	_ = model.SetBossVolcanoSyncErrorForVersion(account.Id, credentialVersion, "")
	return nil
}

func SyncBossVolcanoAccount(c *gin.Context) {
	id, ok := parseBossVolcanoAccountId(c)
	if !ok {
		return
	}
	account, err := model.GetBossVolcanoAccount(id)
	if err != nil {
		common.ApiErrorMsg(c, "火山账户不存在")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Minute)
	defer cancel()
	if err := syncBossVolcanoAccount(ctx, account); err != nil {
		common.ApiErrorMsg(c, err.Error())
		return
	}
	if updated, err := model.GetBossVolcanoAccount(id); err == nil {
		account = updated
	}
	common.ApiSuccess(c, bossVolcanoAccountToView(account))
}

func SyncBossVolcanoAccounts(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Minute)
	defer cancel()
	result, err := syncEnabledBossVolcanoAccounts(ctx, nil)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if len(result.failures) > 0 {
		common.ApiErrorMsg(c, strings.Join(result.failures, "\n"))
		return
	}
	common.ApiSuccess(c, gin.H{"successes": result.successes})
}

type bossVolcanoSyncResult struct {
	successes int
	failedIDs []int
	failures  []string
}

func syncEnabledBossVolcanoAccounts(ctx context.Context, onlyIDs map[int]struct{}) (bossVolcanoSyncResult, error) {
	accounts, err := model.ListBossVolcanoAccounts()
	if err != nil {
		return bossVolcanoSyncResult{}, err
	}
	result := bossVolcanoSyncResult{}
	for i := range accounts {
		if !accounts[i].Enabled {
			continue
		}
		if onlyIDs != nil {
			if _, ok := onlyIDs[accounts[i].Id]; !ok {
				continue
			}
		}
		if err := syncBossVolcanoAccount(ctx, &accounts[i]); err != nil {
			result.failedIDs = append(result.failedIDs, accounts[i].Id)
			result.failures = append(result.failures, accounts[i].Name+"："+err.Error())
			continue
		}
		result.successes++
	}
	return result, nil
}
