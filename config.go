package hwobs

import (
	"strings"
	"time"
)

// Config 是华为云 OBS 存储插件的完整配置，对应 application.yml 中 go.obs 节点。
//
// 多 bucket：buckets 为空时以 singleBucket 工作（单桶模式）；
// buckets 非空时通过 Get(name) 区分不同用途的桶（如公共读资源桶 / 私有文件桶）。
//
// 与七牛 Kodo / 阿里云 OSS 的异同：同样通过 endpoint 定位服务（桶无需单独域名）；
// 华为云 endpoint 形如 https://obs.cn-north-4.myhuaweicloud.com，region 可自动推断。
type Config struct {
	// Enabled 是否启用（go.config.used 已包含 obs 时仍可用此开关二次控制）
	Enabled bool `yaml:"enabled"`
	// AccessKey 华为云访问密钥 AK
	AccessKey string `yaml:"accessKey"`
	// SecretKey 华为云访问密钥 SK
	SecretKey string `yaml:"secretKey"`
	// SecurityToken 可选，临时访问密钥的 SecurityToken
	SecurityToken string `yaml:"securityToken"`
	// Endpoint 地域节点（必填），如 https://obs.cn-north-4.myhuaweicloud.com
	Endpoint string `yaml:"endpoint"`
	// Region 区域，如 cn-north-4；留空时自动从 endpoint 推断
	Region string `yaml:"region"`
	// PathStyle 是否使用路径风格寻址（https://endpoint/bucket/key），默认虚拟托管（https://bucket.endpoint/key）
	PathStyle bool `yaml:"pathStyle"`
	// CustomDomain endpoint 是否为自定义域名
	CustomDomain bool `yaml:"customDomain"`
	// MaxRetryCount 请求失败重试次数，默认 3
	MaxRetryCount int `yaml:"maxRetryCount"`
	// PresignExpiry 预签名 URL 默认有效期（秒），默认 3600
	PresignExpiry int `yaml:"presignExpiry"`
	// PartSize 分片上传单片大小（字节），默认 5MB
	PartSize int64 `yaml:"partSize"`
	// ResumeThreshold 超过该字节数启用分片上传，<=0 时走默认 100MB
	ResumeThreshold int64 `yaml:"resumeThreshold"`
	// SingleBucket 单桶模式桶名
	SingleBucket string `yaml:"singleBucket"`
	// Public 单桶模式是否公共读，默认 false（私有桶，Presign 生成签名 URL）
	Public bool `yaml:"public"`
	// DefaultContentType 单桶模式上传时未指定 ContentType 的默认值
	DefaultContentType string `yaml:"defaultContentType"`
	// Buckets 多桶配置
	Buckets []BucketConfig `yaml:"buckets"`
}

// BucketConfig 单个桶的配置
type BucketConfig struct {
	// Name 桶名（必填）
	Name string `yaml:"name"`
	// Public 是否为公共读桶，默认 false
	Public bool `yaml:"public"`
	// DefaultContentType 该桶上传时未指定 ContentType 时的默认值
	DefaultContentType string `yaml:"defaultContentType"`
}

// defaultPartSize 分片上传默认单片大小（5MB）
const defaultPartSize int64 = 5 * 1024 * 1024

// normalize 填充默认值
func (c *Config) normalize() {
	if c.Region == "" {
		c.Region = regionFromEndpoint(c.Endpoint)
	}
	if c.MaxRetryCount <= 0 {
		c.MaxRetryCount = 3
	}
	if c.PresignExpiry <= 0 {
		c.PresignExpiry = 3600
	}
	if c.PartSize <= 0 {
		c.PartSize = defaultPartSize
	}
	if c.ResumeThreshold < 0 {
		c.ResumeThreshold = 0
	}
}

// presignDuration 返回预签名有效期
func (c *Config) presignDuration() time.Duration {
	return time.Duration(c.PresignExpiry) * time.Second
}

// regionFromEndpoint 从 endpoint 推断 region。
// 支持 https://obs.cn-north-4.myhuaweicloud.com -> cn-north-4；
// 自定义域名无法可靠推断时返回空串。
func regionFromEndpoint(endpoint string) string {
	if endpoint == "" {
		return ""
	}
	host := endpoint
	if i := strings.Index(host, "://"); i >= 0 {
		host = host[i+3:]
	}
	if i := strings.Index(host, "/"); i >= 0 {
		host = host[:i]
	}
	parts := strings.Split(host, ".")
	// obs.cn-north-4.myhuaweicloud.com -> ["obs","cn-north-4","myhuaweicloud","com"]
	if len(parts) >= 3 && strings.HasPrefix(parts[0], "obs") {
		return parts[1]
	}
	return ""
}
