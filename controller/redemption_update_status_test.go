package controller

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func putJSONWithQuery(t *testing.T, handler gin.HandlerFunc, rawQuery, body string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPut, "/x?"+rawQuery, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	handler(c)
	return w
}

func TestUpdateRedemption_StatusOnlyCannotReopenUsedCode(t *testing.T) {
	db := setupExpireConfigDB(t)
	used := &model.Redemption{
		UserId:       1,
		Key:          "controller-used-redemption-00001",
		Status:       common.RedemptionCodeStatusUsed,
		Name:         "used",
		Quota:        68493,
		RewardType:   model.RedemptionRewardPoints,
		UsedUserId:   314,
		RedeemedTime: common.GetTimestamp(),
	}
	require.NoError(t, db.Create(used).Error)

	w := putJSON(t, UpdateRedemption,
		`{"id":`+strconv.Itoa(used.Id)+`,"name":"used-renamed","quota":68493,"expired_time":0,"points_expire_days":7,"status":1}`,
		map[string]int{"id": 1})
	require.Contains(t, w.Body.String(), `"success":true`)
	var afterEdit model.Redemption
	require.NoError(t, db.First(&afterEdit, used.Id).Error)
	require.Equal(t, common.RedemptionCodeStatusUsed, afterEdit.Status)
	require.Equal(t, "used-renamed", afterEdit.Name, "普通编辑的其他字段仍应保存")

	w = putJSONWithQuery(t, UpdateRedemption, "status_only=true",
		`{"id":`+strconv.Itoa(used.Id)+`,"status":1}`)
	require.Contains(t, w.Body.String(), `"success":false`)
	require.NoError(t, db.First(&afterEdit, used.Id).Error)
	require.Equal(t, common.RedemptionCodeStatusUsed, afterEdit.Status)

	unused := &model.Redemption{
		UserId:     1,
		Key:        "controller-unused-redemption-001",
		Status:     common.RedemptionCodeStatusEnabled,
		Name:       "unused",
		Quota:      68493,
		RewardType: model.RedemptionRewardPoints,
	}
	require.NoError(t, db.Create(unused).Error)

	w = putJSONWithQuery(t, UpdateRedemption, "status_only=true",
		`{"id":`+strconv.Itoa(unused.Id)+`,"status":2}`)
	require.Contains(t, w.Body.String(), `"success":true`)
	var afterDisable model.Redemption
	require.NoError(t, db.First(&afterDisable, unused.Id).Error)
	require.Equal(t, common.RedemptionCodeStatusDisabled, afterDisable.Status)
}
