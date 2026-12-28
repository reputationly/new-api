package controller

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

func TestGetSelfExposesHasPasswordWithoutHash(t *testing.T) {
	db := setupRegisterTestDB(t)
	users := []*model.User{
		{
			Username: "self-local-password",
			Password: "hashed-local-password",
			AffCode:  "aff-self-local",
			Role:     common.RoleCommonUser,
			Status:   common.UserStatusEnabled,
		},
		{
			Username: "self-oauth-only",
			AffCode:  "aff-self-oauth",
			Role:     common.RoleCommonUser,
			Status:   common.UserStatusEnabled,
		},
	}
	for _, user := range users {
		if err := db.Create(user).Error; err != nil {
			t.Fatalf("create user %q: %v", user.Username, err)
		}
	}

	for _, tc := range []struct {
		name string
		user *model.User
		want bool
	}{
		{name: "local password", user: users[0], want: true},
		{name: "oauth only", user: users[1], want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Set("id", tc.user.Id)
			c.Set("role", tc.user.Role)

			GetSelf(c)

			var response struct {
				Success bool           `json:"success"`
				Data    map[string]any `json:"data"`
			}
			if err := common.Unmarshal(rec.Body.Bytes(), &response); err != nil {
				t.Fatalf("decode GetSelf response: %v", err)
			}
			if !response.Success {
				t.Fatalf("GetSelf failed: %s", rec.Body.String())
			}
			got, ok := response.Data["has_password"].(bool)
			if !ok || got != tc.want {
				t.Fatalf("has_password = %v, want %v", response.Data["has_password"], tc.want)
			}
			if _, leaked := response.Data["password"]; leaked {
				t.Fatal("GetSelf response must not expose password hash")
			}
		})
	}
}
