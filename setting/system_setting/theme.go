package system_setting

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

type ThemeSettings struct {
	Frontend string `json:"frontend"`
}

var themeSettings = ThemeSettings{
	Frontend: "classic",
}

func init() {
	config.GlobalConfig.Register("theme", &themeSettings)
	config.GlobalConfig.RegisterSnapshot("theme")
	syncThemeToCommon()
}

func syncThemeToCommon() {
	common.SetTheme(GetThemeSettings().Frontend)
}

func GetThemeSettings() *ThemeSettings {
	return config.GetSnapshot[ThemeSettings]("theme")
}

// UpdateAndSyncTheme syncs the theme config to common after DB load.
func UpdateAndSyncTheme() {
	syncThemeToCommon()
}
