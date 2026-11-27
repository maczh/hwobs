package hwobs

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"time"

	hwobs "github.com/huaweicloud/huaweicloud-sdk-go-obs/obs"
	"github.com/sadlil/gologger"
	"gopkg.in/yaml.v3"
)

// obsClient 是华为云 OBS 存储插件，实现 mgin.MginPlugin 接口。
//
// 用法：
//
//	mgin.UsePlugin("obs", obs.NewOBS())
//	// 或手动初始化：
//	o := obs.NewOBS()
//	o.Init(configBytes) // configBytes 为 go.obs 节点的 yaml 字节
//
// 业务侧取桶：
//
//	b := obs.GetOBS().Default()       // 默认桶
//	b := obs.GetOBS().Get("avatar")   // 指定桶
//	b.Upload(ctx, "users/1.png", data, "image/png")
type obsClient struct {
	cfg      *Config
	client   *hwobs.ObsClient
	buckets  map[string]*Bucket
	order    []string
	clientMu sync.RWMutex
}

var (
	instance *obsClient
	once     sync.Once
)

var logger = gologger.GetLogger()

// defaultResumeThreshold 当未配置 ResumeThreshold 时，超过该大小自动改用分片上传
const defaultResumeThreshold int64 = 100 * 1024 * 1024 // 100MB

// NewOBS 创建（或返回单例）华为云 OBS 存储插件
func NewOBS() *obsClient {
	once.Do(func() {
		instance = &obsClient{buckets: make(map[string]*Bucket)}
	})
	return instance
}

// GetOBS 返回全局 obsClient 插件单例
func GetOBS() *obsClient {
	return NewOBS()
}

// Init 实现 mgin.MginPlugin 接口，解析配置并建立客户端。
// configData 为 go.obs 节点对应的 yaml 字节。
func (o *obsClient) Init(configData []byte) {
	o.clientMu.Lock()
	defer o.clientMu.Unlock()
	if len(configData) == 0 {
		logger.Error("[obs] 配置为空，未初始化")
		return
	}
	cfg := &Config{}
	if err := yaml.Unmarshal(configData, cfg); err != nil {
		logger.Error("[obs] 配置解析失败: " + err.Error())
		return
	}
	cfg.normalize()
	if cfg.AccessKey == "" || cfg.SecretKey == "" {
		logger.Error("[obs] accessKey/secretKey 未配置，OBS 插件未初始化")
		return
	}
	if cfg.Endpoint == "" {
		logger.Error("[obs] endpoint 未配置，OBS 插件未初始化")
		return
	}
	// 注意：hwobs 的 configurer 是未导出类型，无法显式声明切片，故按是否有临时凭证分两路调用
	var (
		err     error
		client  *hwobs.ObsClient
		buckets = make(map[string]*Bucket)
		order   []string
	)
	if cfg.SecurityToken != "" {
		client, err = hwobs.New(cfg.AccessKey, cfg.SecretKey, cfg.Endpoint,
			hwobs.WithMaxRetryCount(cfg.MaxRetryCount),
			hwobs.WithPathStyle(cfg.PathStyle),
			hwobs.WithCustomDomainName(cfg.CustomDomain),
			hwobs.WithSecurityToken(cfg.SecurityToken))
	} else {
		client, err = hwobs.New(cfg.AccessKey, cfg.SecretKey, cfg.Endpoint,
			hwobs.WithMaxRetryCount(cfg.MaxRetryCount),
			hwobs.WithPathStyle(cfg.PathStyle),
			hwobs.WithCustomDomainName(cfg.CustomDomain))
	}
	if err != nil || client == nil {
		if err == nil {
			err = errors.New("OBS SDK returned nil client")
		}
		logger.Error("[obs] 客户端创建失败: " + err.Error())
		return
	}

	// 构建桶客户端
	bucketNames := make([]string, 0)
	if len(cfg.Buckets) == 0 {
		if cfg.SingleBucket == "" {
			logger.Error("[obs] 未配置 buckets 也未配置 singleBucket，OBS 插件未初始化")
			return
		}
		bucketNames = append(bucketNames, cfg.SingleBucket)
	} else {
		seen := make(map[string]struct{}, len(cfg.Buckets))
		for _, b := range cfg.Buckets {
			name := strings.TrimSpace(b.Name)
			if name == "" {
				continue
			}
			if _, exists := seen[name]; exists {
				continue
			}
			seen[name] = struct{}{}
			bucketNames = append(bucketNames, name)
		}
	}
	if len(bucketNames) == 0 {
		logger.Error("[obs] 未找到有效桶名，OBS 插件未初始化")
		return
	}
	for _, name := range bucketNames {
		b := newBucket(cfg, client, name)
		buckets[name] = b
		order = append(order, name)
	}
	o.cfg, o.client, o.buckets, o.order = cfg, client, buckets, order
	logger.Info("[obs] 存储插件已初始化, endpoint=" + cfg.Endpoint + ", 桶=" + strings.Join(bucketNames, ","))
}

// newBucket 为指定桶名构造客户端
func (o *obsClient) newBucket(name string) *Bucket {
	if o.cfg == nil {
		return nil
	}
	return newBucket(o.cfg, o.client, name)
}

func newBucket(cfg *Config, client *hwobs.ObsClient, name string) *Bucket {
	publicRead := false
	defaultCT := ""
	found := false
	for _, b := range cfg.Buckets {
		if b.Name == name {
			publicRead = b.Public
			defaultCT = b.DefaultContentType
			found = true
			break
		}
	}
	// 单桶模式从顶层取 public/defaultContentType
	if !found && name == cfg.SingleBucket {
		publicRead = cfg.Public
		defaultCT = cfg.DefaultContentType
	}
	return &Bucket{
		name:       name,
		publicRead: publicRead,
		defaultCT:  defaultCT,
		cfg:        cfg,
		client:     client,
	}
}

// Default 返回默认桶（buckets 第一个，或 singleBucket）
func (o *obsClient) Default() *Bucket {
	o.clientMu.RLock()
	defer o.clientMu.RUnlock()
	if len(o.order) == 0 {
		return nil
	}
	return o.buckets[o.order[0]]
}

// Get 按桶名返回桶客户端，不存在返回 nil
func (o *obsClient) Get(name string) *Bucket {
	o.clientMu.RLock()
	defer o.clientMu.RUnlock()
	return o.buckets[name]
}

// Close 实现 mgin.MginPlugin 接口。OBS 客户端无持久连接，此处仅做清理。
func (o *obsClient) Close() {
	o.clientMu.Lock()
	o.buckets = make(map[string]*Bucket)
	o.order = nil
	o.clientMu.Unlock()
	logger.Info("[obs] 存储插件已关闭")
}

// Check 实现 mgin.MginPlugin 接口，对默认桶做一次 HeadBucket 探活。
func (o *obsClient) Check() error {
	b := o.Default()
	if b == nil {
		return errors.New("obs 未初始化")
	}
	return b.Check(context.Background())
}

// ---------------------------------------------------------------- Bucket

// Bucket 代表一个华为云 OBS 桶的客户端，提供上传/下载/删除/列举/预签名/分片上传等操作。
// 注意：OBS Go SDK 的方法不接受 context.Context，此处保留 ctx 仅为对齐插件接口。
type Bucket struct {
	name       string
	publicRead bool
	defaultCT  string
	cfg        *Config
	client     *hwobs.ObsClient
}

func (b *Bucket) validate() error {
	if b == nil {
		return errors.New("obs bucket is nil")
	}
	if b.client == nil {
		return errors.New("obs client is not initialized or already closed")
	}
	if b.cfg == nil {
		return errors.New("obs bucket configuration is unavailable")
	}
	return nil
}

// Name 返回桶名
func (b *Bucket) Name() string {
	if b == nil {
		return ""
	}
	return b.name
}

// IsPublicRead 是否公共读桶
func (b *Bucket) IsPublicRead() bool { return b != nil && b.publicRead }

// Check 探活：HeadBucket
func (b *Bucket) Check(ctx context.Context) error {
	if err := b.validate(); err != nil {
		return err
	}
	_, err := b.client.HeadBucket(b.name)
	return wrapErr(err)
}

// PutObject / Put 别名：上传字节
func (b *Bucket) Put(ctx context.Context, key string, data []byte, contentType string) error {
	return b.Upload(ctx, key, bytes.NewReader(data), contentType)
}

// Upload 上传一个 Reader 内容到指定 key。
// contentType 为空时使用桶的默认类型，再为空时按扩展名推断，仍为空则 application/octet-stream。
// 内部按文件大小自动选择简单上传（PutObject）或分片上传。
func (b *Bucket) Upload(ctx context.Context, key string, body io.Reader, contentType string) error {
	if err := b.validate(); err != nil {
		return err
	}
	if body == nil {
		return errors.New("upload body is nil")
	}
	if contentType == "" {
		contentType = b.resolveContentType(key)
	}
	reader, size, err := asBytesReader(body)
	if err != nil {
		return wrapErr(err)
	}
	if b.shouldResume(size) {
		_, err := b.UploadMultipart(ctx, key, contentType, reader, 0)
		return err
	}
	input := &hwobs.PutObjectInput{}
	input.Bucket = b.name
	input.Key = key
	input.Body = reader
	input.ContentType = contentType
	input.ContentLength = size
	_, err = b.client.PutObject(input)
	return wrapErr(err)
}

// UploadBytes 便捷方法：直接上传字节切片
func (b *Bucket) UploadBytes(ctx context.Context, key string, data []byte, contentType string) error {
	return b.Put(ctx, key, data, contentType)
}

// Download 将指定 key 的内容写入 w（io.WriterAt）。SDK 内部自带签名，私有桶同样可直接读取。
func (b *Bucket) Download(ctx context.Context, key string, w io.WriterAt) error {
	if err := b.validate(); err != nil {
		return err
	}
	if w == nil {
		return errors.New("download writer is nil")
	}
	input := &hwobs.GetObjectInput{}
	input.Bucket = b.name
	input.Key = key
	output, err := b.client.GetObject(input)
	if err != nil {
		return wrapErr(err)
	}
	if output == nil || output.Body == nil {
		return errors.New("OBS SDK returned empty object response")
	}
	defer output.Body.Close()
	aw := &writeAtWriter{w: w}
	if _, err := io.Copy(aw, output.Body); err != nil {
		return wrapErr(err)
	}
	return nil
}

// DownloadBytes 下载指定 key 的完整内容并返回字节切片。
func (b *Bucket) DownloadBytes(ctx context.Context, key string) ([]byte, error) {
	buf := &writeAtBuf{}
	if err := b.Download(ctx, key, buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Delete 删除指定 key，不存在不报错。
func (b *Bucket) Delete(ctx context.Context, key string) error {
	if err := b.validate(); err != nil {
		return err
	}
	input := &hwobs.DeleteObjectInput{Bucket: b.name, Key: key}
	_, err := b.client.DeleteObject(input)
	if err != nil {
		if isNotFound(err) {
			return nil
		}
		return wrapErr(err)
	}
	return nil
}

// Exists 判断 key 是否存在
func (b *Bucket) Exists(ctx context.Context, key string) (bool, error) {
	if err := b.validate(); err != nil {
		return false, err
	}
	input := &hwobs.HeadObjectInput{Bucket: b.name, Key: key}
	_, err := b.client.HeadObject(input)
	if err != nil {
		if isNotFound(err) {
			return false, nil
		}
		return false, wrapErr(err)
	}
	return true, nil
}

// List 列举桶内对象，prefix 为前缀过滤，max 为最大返回数量（<=0 取 1000）。
// 返回的 ObjectInfo 含 Key/Size/LastModified/ETag；OBS 列举接口不返回 ContentType，故该字段为空。
func (b *Bucket) List(ctx context.Context, prefix string, max int32) ([]ObjectInfo, error) {
	if err := b.validate(); err != nil {
		return nil, err
	}
	if max <= 0 {
		max = 1000
	}
	input := &hwobs.ListObjectsInput{}
	input.Bucket = b.name
	input.Prefix = prefix
	input.MaxKeys = int(max)
	output, err := b.client.ListObjects(input)
	if err != nil {
		return nil, wrapErr(err)
	}
	if output == nil {
		return nil, errors.New("OBS SDK returned empty list response")
	}
	list := make([]ObjectInfo, 0, len(output.Contents))
	for _, o := range output.Contents {
		list = append(list, ObjectInfo{
			Key:          o.Key,
			Size:         o.Size,
			ETag:         o.ETag,
			LastModified: o.LastModified,
		})
	}
	return list, nil
}

// Presign 生成下载预签名 URL，有效期使用配置的 presignExpiry。
// 公共读桶直接拼接永久可访问的公开 URL；私有桶返回带签名的 URL。
func (b *Bucket) Presign(ctx context.Context, key string) (string, error) {
	if err := b.validate(); err != nil {
		return "", err
	}
	if b.publicRead {
		return b.publicURL(key), nil
	}
	input := &hwobs.CreateSignedUrlInput{}
	input.Method = hwobs.HttpMethodGet
	input.Bucket = b.name
	input.Key = key
	input.Expires = b.expiresSeconds()
	output, err := b.client.CreateSignedUrl(input)
	if err != nil {
		return "", wrapErr(err)
	}
	if output == nil {
		return "", errors.New("OBS SDK returned empty signed URL response")
	}
	return output.SignedUrl, nil
}

// PresignUpload 生成上传预签名 URL（客户端直传），有效期使用配置的 presignExpiry。
func (b *Bucket) PresignUpload(ctx context.Context, key string) (string, error) {
	if err := b.validate(); err != nil {
		return "", err
	}
	input := &hwobs.CreateSignedUrlInput{}
	input.Method = hwobs.HttpMethodPut
	input.Bucket = b.name
	input.Key = key
	input.Expires = b.expiresSeconds()
	output, err := b.client.CreateSignedUrl(input)
	if err != nil {
		return "", wrapErr(err)
	}
	if output == nil {
		return "", errors.New("OBS SDK returned empty signed URL response")
	}
	return output.SignedUrl, nil
}

// UploadMultipart 分片上传（适合超大文件），返回最终 ETag。
// partSize <= 0 时使用配置或默认 5MB；异常时自动中止分片任务避免产生碎片。
func (b *Bucket) UploadMultipart(ctx context.Context, key, contentType string, body io.Reader, partSize int64) (string, error) {
	if err := b.validate(); err != nil {
		return "", err
	}
	if body == nil {
		return "", errors.New("upload body is nil")
	}
	if contentType == "" {
		contentType = b.resolveContentType(key)
	}
	reader, _, err := asBytesReader(body)
	if err != nil {
		return "", wrapErr(err)
	}
	if partSize <= 0 {
		if b.cfg != nil && b.cfg.PartSize > 0 {
			partSize = b.cfg.PartSize
		} else {
			partSize = defaultPartSize
		}
	}
	if partSize > int64(int(^uint(0)>>1)) {
		return "", errors.New("multipart part size is too large")
	}
	if partSize > 5*1024*1024*1024 {
		return "", errors.New("multipart part size exceeds OBS limit")
	}

	// 1) 初始化分片任务
	initInput := &hwobs.InitiateMultipartUploadInput{}
	initInput.Bucket = b.name
	initInput.Key = key
	initInput.ContentType = contentType
	initOut, err := b.client.InitiateMultipartUpload(initInput)
	if err != nil {
		return "", wrapErr(err)
	}
	if initOut == nil || initOut.UploadId == "" {
		return "", errors.New("OBS SDK returned empty multipart upload ID")
	}
	uploadID := initOut.UploadId

	parts := make([]hwobs.Part, 0)
	buf := make([]byte, partSize)
	partNum := 1
	defer func() {
		// 异常时中止分片任务，避免产生碎片
		if err != nil {
			abortInput := &hwobs.AbortMultipartUploadInput{}
			abortInput.Bucket = b.name
			abortInput.Key = key
			abortInput.UploadId = uploadID
			_, _ = b.client.AbortMultipartUpload(abortInput)
		}
	}()
	for {
		n, readErr := io.ReadFull(reader, buf)
		if n > 0 {
			partInput := &hwobs.UploadPartInput{}
			partInput.Bucket = b.name
			partInput.Key = key
			partInput.UploadId = uploadID
			partInput.PartNumber = partNum
			partInput.Body = bytes.NewReader(buf[:n])
			partInput.PartSize = int64(n)
			partOut, perr := b.client.UploadPart(partInput)
			if perr != nil {
				err = perr
				return "", wrapErr(perr)
			}
			if partOut == nil {
				err = errors.New("OBS SDK returned empty uploaded part response")
				return "", err
			}
			parts = append(parts, hwobs.Part{PartNumber: partNum, ETag: partOut.ETag})
			partNum++
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil && readErr != io.ErrUnexpectedEOF {
			err = readErr
			return "", wrapErr(readErr)
		}
	}
	// 2) 完成分片任务
	compInput := &hwobs.CompleteMultipartUploadInput{}
	compInput.Bucket = b.name
	compInput.Key = key
	compInput.UploadId = uploadID
	compInput.Parts = parts
	compOut, cerr := b.client.CompleteMultipartUpload(compInput)
	if cerr != nil {
		err = cerr
		return "", wrapErr(cerr)
	}
	if compOut == nil {
		err = errors.New("OBS SDK returned empty multipart completion response")
		return "", err
	}
	return compOut.ETag, nil
}

// expiresSeconds 预签名有效期（秒）
func (b *Bucket) expiresSeconds() int {
	if b == nil || b.cfg == nil {
		return 3600
	}
	sec := int(b.cfg.presignDuration() / time.Second)
	if sec <= 0 {
		return 3600
	}
	return sec
}

// publicURL 拼接公共读桶的公开访问 URL
func (b *Bucket) publicURL(key string) string {
	if b == nil || b.cfg == nil {
		return ""
	}
	ep := strings.TrimSuffix(b.cfg.Endpoint, "/")
	if b.cfg.CustomDomain {
		// 自定义域名已包含桶映射
		return ep + "/" + key
	}
	if b.cfg.PathStyle {
		return ep + "/" + b.name + "/" + key
	}
	// 虚拟托管风格：https://bucket.obs.cn-north-4.myhuaweicloud.com/key
	scheme := "https://"
	host := ep
	if i := strings.Index(host, "://"); i >= 0 {
		scheme = host[:i+3]
		host = host[i+3:]
	}
	return scheme + b.name + "." + host + "/" + key
}

// shouldResume 是否启用分片上传
func (b *Bucket) shouldResume(size int64) bool {
	if b == nil || b.cfg == nil {
		return false
	}
	if b.cfg.ResumeThreshold > 0 {
		return size > b.cfg.ResumeThreshold
	}
	return size > defaultResumeThreshold
}

// resolveContentType 推断内容类型
func (b *Bucket) resolveContentType(key string) string {
	if b == nil {
		return "application/octet-stream"
	}
	if b.defaultCT != "" {
		return b.defaultCT
	}
	ext := strings.ToLower(filepath.Ext(key))
	switch ext {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".svg":
		return "image/svg+xml"
	case ".pdf":
		return "application/pdf"
	case ".txt":
		return "text/plain"
	case ".html", ".htm":
		return "text/html"
	case ".json":
		return "application/json"
	case ".xml":
		return "application/xml"
	case ".zip":
		return "application/zip"
	case ".mp4":
		return "video/mp4"
	case ".mp3":
		return "audio/mpeg"
	case ".css":
		return "text/css"
	case ".js":
		return "application/javascript"
	default:
		return "application/octet-stream"
	}
}

// ObjectInfo 列举返回的对象摘要
type ObjectInfo struct {
	Key          string
	Size         int64
	LastModified time.Time
	ETag         string
	// ContentType OBS 列举接口不返回该字段，恒为空（如需可再调 HeadObject）
	ContentType string
}

// ---------------------------------------------------------------- 辅助

// asBytesReader 将任意 io.Reader 规整为 *bytes.Reader 及其长度。
// 已知长度的 *bytes.Reader / *bytes.Buffer 直接取长度；其余先读全到内存。
func asBytesReader(r io.Reader) (*bytes.Reader, int64, error) {
	if br, ok := r.(*bytes.Reader); ok {
		return br, int64(br.Len()), nil
	}
	if bb, ok := r.(*bytes.Buffer); ok {
		data := bb.Bytes()
		return bytes.NewReader(data), int64(len(data)), nil
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, 0, err
	}
	return bytes.NewReader(data), int64(len(data)), nil
}

// writeAtWriter 将 io.WriterAt 适配为 io.Writer（流式写入，不占额外内存）
type writeAtWriter struct {
	w   io.WriterAt
	off int64
}

func (a *writeAtWriter) Write(p []byte) (int, error) {
	if a == nil || a.w == nil {
		return 0, errors.New("download writer is nil")
	}
	n, err := a.w.WriteAt(p, a.off)
	a.off += int64(n)
	return n, err
}

// writeAtBuf 简单的可增长 WriteAt 缓冲，用于 DownloadBytes
type writeAtBuf struct {
	buf []byte
}

func (b *writeAtBuf) WriteAt(p []byte, off int64) (int, error) {
	if b == nil {
		return 0, errors.New("download buffer is nil")
	}
	if off < 0 || off > int64(int(^uint(0)>>1))-int64(len(p)) {
		return 0, errors.New("invalid write offset")
	}
	end := off + int64(len(p))
	if end > int64(len(b.buf)) {
		if int64(cap(b.buf)) < end {
			newCap := end
			if end <= int64(int(^uint(0)>>1))/2 {
				newCap = end * 2
			}
			nb := make([]byte, len(b.buf), int(newCap))
			copy(nb, b.buf)
			b.buf = nb
		}
		b.buf = b.buf[:end]
	}
	copy(b.buf[off:], p)
	return len(p), nil
}

func (b *writeAtBuf) Bytes() []byte { return b.buf }

// isNotFound 判断华为云错误是否为「对象/桶不存在」
func isNotFound(err error) bool {
	if err == nil {
		return false
	}
	// ObsError 的 Error() 为值接收者，故按值断言
	var obsErr hwobs.ObsError
	if errors.As(err, &obsErr) {
		return obsErr.Status == "404" ||
			obsErr.Code == "NoSuchKey" ||
			obsErr.Code == "NoSuchBucket"
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "404") ||
		strings.Contains(msg, "nosuchkey") ||
		strings.Contains(msg, "nosuchbucket") ||
		strings.Contains(msg, "not found") ||
		strings.Contains(msg, "no such")
}

// wrapErr 将存储错误原样返回（统一收敛点，便于后续扩展错误包装）
func wrapErr(err error) error {
	if err == nil {
		return nil
	}
	return err
}
