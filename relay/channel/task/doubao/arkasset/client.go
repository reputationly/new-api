// Package arkasset 对接方舟素材库（Action 协议，Version=2024-01-01），把客户上传的参考图 /
// 视频先入库、再以 asset://<id> 调视频生成——Seedance 2.x 直传含人脸的素材会被输入审核拦截
// （InputImageSensitiveContentDetected.PrivacyInformation），入库后按虚拟人像素材使用。
//
// 鉴权：火山官方素材接口只收 AK/SK 签名；界云等兼容网关另外接受 Bearer API Key。
// 配了 AK/SK 就签名，否则回落到渠道自身的 API Key。
package arkasset

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const (
	apiVersion    = "2024-01-01"
	groupTypeAIGC = "AIGC"

	AssetTypeImage = "Image"
	AssetTypeVideo = "Video"

	StatusActive     = "Active"
	StatusFailed     = "Failed"
	StatusProcessing = "Processing"

	maxResponseBytes = 1 << 20
)

type Config struct {
	Endpoint    string // 素材 Action 的根地址，如 https://ark.cn-beijing.volcengineapi.com
	AccessKey   string
	SecretKey   string
	APIKey      string // AK/SK 缺省时的 Bearer 回落
	ProjectName string
}

func (c Config) signing() bool {
	return c.AccessKey != "" && c.SecretKey != ""
}

// APIError 是素材接口 ResponseMetadata.Error 里的业务错误（或无错误体的非 2xx）。
type APIError struct {
	Action     string
	HTTPStatus int
	Code       string
	Message    string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("ark asset %s failed (http %d): %s %s", e.Action, e.HTTPStatus, e.Code, e.Message)
}

type Client struct {
	cfg  Config
	http *http.Client
	now  func() time.Time
}

func NewClient(cfg Config, httpClient *http.Client) *Client {
	if cfg.ProjectName == "" {
		cfg.ProjectName = "default"
	}
	return &Client{cfg: cfg, http: httpClient, now: time.Now}
}

type envelope struct {
	ResponseMetadata struct {
		RequestID string `json:"RequestId"`
		Error     *struct {
			Code    string `json:"Code"`
			Message string `json:"Message"`
		} `json:"Error"`
	} `json:"ResponseMetadata"`
	Result json.RawMessage `json:"Result"`
}

// Call 调用任意素材 Action。in 为请求体（ProjectName 缺省时由客户端补），out 接收 Result。
func (c *Client) Call(ctx context.Context, action string, in, out any) error {
	return c.call(ctx, action, in, out)
}

// ProjectName 当前客户端使用的项目名。
func (c *Client) ProjectName() string {
	return c.cfg.ProjectName
}

func (c *Client) call(ctx context.Context, action string, in, out any) error {
	// ProjectName 缺省时由客户端补——复制一份再补，不改调用方传入的 map。
	if m, ok := in.(map[string]any); ok {
		if _, has := m["ProjectName"]; !has {
			cp := make(map[string]any, len(m)+1)
			for k, v := range m {
				cp[k] = v
			}
			cp["ProjectName"] = c.cfg.ProjectName
			in = cp
		}
	}
	body, err := common.Marshal(in)
	if err != nil {
		return err
	}
	endpoint := strings.TrimRight(c.cfg.Endpoint, "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		endpoint+"/?Action="+action+"&Version="+apiVersion, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.cfg.signing() {
		if serr := signRequest(req, body, c.cfg.AccessKey, c.cfg.SecretKey, c.now()); serr != nil {
			return serr
		}
	} else {
		req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return err
	}

	var env envelope
	decodeErr := common.Unmarshal(raw, &env)
	// 非 2xx 且连方舟信封的骨架都没有：这个地址多半不是方舟素材接口（例如填了移动云的 REST 网关）。
	// 5xx 除外——那是网关/代理的错误页，跟协议无关，判成「协议选错」只会把排查带偏。
	noEnvelope := decodeErr != nil ||
		(resp.StatusCode >= 300 && env.ResponseMetadata.Error == nil &&
			env.ResponseMetadata.RequestID == "" && len(env.Result) == 0)
	if noEnvelope && resp.StatusCode < 500 {
		return &ProtocolMismatchError{Protocol: ProtocolArkLabel, Endpoint: endpoint, Sample: truncate(string(raw), 300)}
	}
	if decodeErr != nil {
		return &APIError{Action: action, HTTPStatus: resp.StatusCode, Message: truncate(string(raw), 300)}
	}
	// 业务错误可能伴随 HTTP 200，必须看 ResponseMetadata.Error。
	if e := env.ResponseMetadata.Error; e != nil && (e.Code != "" || e.Message != "") {
		return &APIError{Action: action, HTTPStatus: resp.StatusCode, Code: e.Code, Message: e.Message}
	}
	if resp.StatusCode >= 300 {
		return &APIError{Action: action, HTTPStatus: resp.StatusCode, Message: truncate(string(raw), 300)}
	}
	if out == nil {
		return nil
	}
	return common.Unmarshal(env.Result, out)
}

type assetGroup struct {
	ID   string `json:"Id"`
	Name string `json:"Name"`
}

// FindGroup 按名称找 AIGC 素材组。接口的 Name 过滤是模糊匹配，这里取精确同名的那个。
func (c *Client) FindGroup(ctx context.Context, name string) (string, error) {
	var out struct {
		Items []assetGroup `json:"Items"`
	}
	err := c.call(ctx, "ListAssetGroups", map[string]any{
		"Filter":      map[string]any{"GroupType": groupTypeAIGC, "Name": name},
		"PageNumber":  1,
		"PageSize":    100,
		"ProjectName": c.cfg.ProjectName,
	}, &out)
	if err != nil {
		return "", err
	}
	for _, g := range out.Items {
		if g.Name == name {
			return g.ID, nil
		}
	}
	return "", nil
}

func (c *Client) CreateGroup(ctx context.Context, name, description string) (string, error) {
	var out struct {
		ID string `json:"Id"`
	}
	err := c.call(ctx, "CreateAssetGroup", map[string]any{
		"Name":        name,
		"Description": description,
		"GroupType":   groupTypeAIGC,
		"ProjectName": c.cfg.ProjectName,
	}, &out)
	return out.ID, err
}

func (c *Client) CreateAsset(ctx context.Context, groupID, url, assetType, name string) (string, error) {
	var out struct {
		ID string `json:"Id"`
	}
	err := c.call(ctx, "CreateAsset", map[string]any{
		"GroupId":     groupID,
		"URL":         url,
		"Name":        name,
		"AssetType":   assetType,
		"ProjectName": c.cfg.ProjectName,
	}, &out)
	return out.ID, err
}

type Asset struct {
	ID         string `json:"Id"`
	Name       string `json:"Name"`
	URL        string `json:"URL"`
	AssetType  string `json:"AssetType"`
	GroupID    string `json:"GroupId"`
	CreateTime string `json:"CreateTime"`
	Status     string `json:"Status"`
	Error      struct {
		Code    string `json:"Code"`
		Message string `json:"Message"`
	} `json:"Error"`
}

func (c *Client) GetAsset(ctx context.Context, id string) (*Asset, error) {
	var out Asset
	if err := c.call(ctx, "GetAsset", map[string]any{"Id": id, "ProjectName": c.cfg.ProjectName}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteAsset 删除素材。素材库回收（自动入库 GC）与用户删除都用它。
func (c *Client) DeleteAsset(ctx context.Context, id string) error {
	return c.call(ctx, "DeleteAsset", map[string]any{"Id": id, "ProjectName": c.cfg.ProjectName}, nil)
}

// AssetGroupDetail ListAssetGroups 返回的组详情。
type AssetGroupDetail struct {
	ID          string `json:"Id"`
	Name        string `json:"Name"`
	Description string `json:"Description"`
	GroupType   string `json:"GroupType"`
	ProjectName string `json:"ProjectName"`
	CreateTime  int64  `json:"CreateTime"`
	UpdateTime  int64  `json:"UpdateTime"`
	AssetCount  int    `json:"AssetCount"`
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
