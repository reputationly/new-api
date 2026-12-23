package ratio_setting

import (
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
)

// 中国法定节假日日历。
//
// 数据来自 NateScarlet/holiday-cn（MIT）：它每天抓取国务院办公厅的年度
// 《部分节假日安排的通知》，把放假的日期标成 isOffDay。这里只收 isOffDay
// 的日期（连休周末也在内），**不收调休上班的周末**——调休上班日仍按星期判定，
// 与 DeepSeek「周一至周五（不含中国法定节假日）」、周末全天空闲的口径一致。
//
// 这是计费热路径上的确定性数据：不联网、不读数据库，也不允许运营在运行时改。
// 每年国务院发布下一年安排后，用 scripts/update_cn_holidays.py 更新
// cn_holidays/ 下的原始 JSON，再发版即可（source 与国务院原文链接在 JSON 内）。
//
//go:embed cn_holidays/*.json
var cnHolidayFS embed.FS

type cnHolidayYearFile struct {
	Year   int      `json:"year"`
	Papers []string `json:"papers"`
	Days   []struct {
		Name     string `json:"name"`
		Date     string `json:"date"`
		IsOffDay bool   `json:"isOffDay"`
	} `json:"days"`
}

var (
	cnHolidayDates = map[string]struct{}{}
	cnHolidayYears []int
)

func init() {
	if err := loadCNHolidays(); err != nil {
		panic(fmt.Sprintf("load embedded CN holidays: %v", err))
	}
}

func loadCNHolidays() error {
	entries, err := fs.ReadDir(cnHolidayFS, "cn_holidays")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := cnHolidayFS.ReadFile("cn_holidays/" + entry.Name())
		if err != nil {
			return err
		}
		var file cnHolidayYearFile
		if err := common.Unmarshal(data, &file); err != nil {
			return fmt.Errorf("%s: %w", entry.Name(), err)
		}
		if file.Year < 1900 {
			return fmt.Errorf("%s: invalid year %d", entry.Name(), file.Year)
		}
		if want := strings.TrimSuffix(entry.Name(), ".json"); want != strconv.Itoa(file.Year) {
			return fmt.Errorf("%s: file name does not match year %d", entry.Name(), file.Year)
		}
		for _, day := range file.Days {
			if !day.IsOffDay {
				continue
			}
			if _, err := time.Parse("2006-01-02", day.Date); err != nil {
				return fmt.Errorf("%s: invalid holiday date %q: %w", entry.Name(), day.Date, err)
			}
			if _, exists := cnHolidayDates[day.Date]; exists {
				return fmt.Errorf("%s: duplicate holiday date %q", entry.Name(), day.Date)
			}
			cnHolidayDates[day.Date] = struct{}{}
		}
		cnHolidayYears = append(cnHolidayYears, file.Year)
	}
	sort.Ints(cnHolidayYears)
	return nil
}

// CNHolidayYears 返回内置节假日数据覆盖的年份（升序，供年度检查）。
func CNHolidayYears() []int {
	return append([]int(nil), cnHolidayYears...)
}

// CNHolidayMissingYears 返回应覆盖但没有内置数据的年份。
//
// 当年始终必须覆盖；11 月起还要把下一年算进来——国务院办公厅通常在 11 月
// 发布下一年的放假安排，没跟上就会把节假日误判成高峰。返回值为升序。
func CNHolidayMissingYears(at time.Time) []int {
	wanted := []int{at.Year()}
	if at.Month() >= time.November {
		wanted = append(wanted, at.Year()+1)
	}
	covered := make(map[int]bool, len(cnHolidayYears))
	for _, year := range cnHolidayYears {
		covered[year] = true
	}
	missing := make([]int, 0, len(wanted))
	for _, year := range wanted {
		if !covered[year] {
			missing = append(missing, year)
		}
	}
	return missing
}

// isCNHolidayDate 判断 at 在 loc 下的日历日是否是中国法定节假日/连休放假日期。
// 窗口自己的时区决定「哪一天」：默认 Asia/Shanghai 与官方口径一致。
func isCNHolidayDate(at time.Time, loc *time.Location) bool {
	_, ok := cnHolidayDates[at.In(loc).Format("2006-01-02")]
	return ok
}
