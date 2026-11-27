package hwobs

import (
	"bytes"
	"errors"
	"testing"
	"time"

	hwobs "github.com/huaweicloud/huaweicloud-sdk-go-obs/obs"
)

func TestConfigNormalize(t *testing.T) {
	c := &Config{Endpoint: "https://obs.cn-north-4.myhuaweicloud.com"}
	c.normalize()
	if c.Region != "cn-north-4" {
		t.Fatalf("Region 应从 endpoint 推断为 cn-north-4, got %s", c.Region)
	}
	if c.MaxRetryCount != 3 {
		t.Fatalf("MaxRetryCount 默认 3, got %d", c.MaxRetryCount)
	}
	if c.PresignExpiry != 3600 {
		t.Fatalf("PresignExpiry 默认 3600, got %d", c.PresignExpiry)
	}
	if c.PartSize != defaultPartSize {
		t.Fatalf("PartSize 默认 5MB, got %d", c.PartSize)
	}
	// 显式 region 不应被覆盖
	c2 := &Config{Endpoint: "https://obs.cn-north-4.myhuaweicloud.com", Region: "cn-south-1"}
	c2.normalize()
	if c2.Region != "cn-south-1" {
		t.Fatalf("显式 Region 不应被覆盖, got %s", c2.Region)
	}
}

func TestRegionFromEndpoint(t *testing.T) {
	cases := map[string]string{
		"https://obs.cn-north-4.myhuaweicloud.com": "cn-north-4",
		"http://obs.cn-south-1.myhuaweicloud.com":  "cn-south-1",
		"obs.cn-east-3.myhuaweicloud.com":          "cn-east-3",
		"https://cdn.example.com":                  "", // 自定义域名无法推断
		"":                                         "",
	}
	for endpoint, want := range cases {
		if got := regionFromEndpoint(endpoint); got != want {
			t.Fatalf("regionFromEndpoint(%q) = %q, want %q", endpoint, got, want)
		}
	}
}

func TestPresignDuration(t *testing.T) {
	c := &Config{PresignExpiry: 900}
	if got := c.presignDuration(); got != 900*time.Second {
		t.Fatalf("presignDuration 应为 900s, got %v", got)
	}
}

func TestExpiresSeconds(t *testing.T) {
	b := &Bucket{name: "test", cfg: &Config{PresignExpiry: 600}}
	if got := b.expiresSeconds(); got != 600 {
		t.Fatalf("expiresSeconds 应为 600, got %d", got)
	}
	// 兜底默认值
	b2 := &Bucket{name: "test", cfg: &Config{}}
	if got := b2.expiresSeconds(); got != 3600 {
		t.Fatalf("未配置时应兜底 3600, got %d", got)
	}
}

func TestPublicURL(t *testing.T) {
	// 虚拟托管风格（默认）
	b := &Bucket{name: "mybucket", cfg: &Config{Endpoint: "https://obs.cn-north-4.myhuaweicloud.com"}}
	want := "https://mybucket.obs.cn-north-4.myhuaweicloud.com/a/b.png"
	if got := b.publicURL("a/b.png"); got != want {
		t.Fatalf("虚拟托管 URL 错误, got %s", got)
	}
	// 路径风格
	b2 := &Bucket{name: "mybucket", cfg: &Config{Endpoint: "https://obs.cn-north-4.myhuaweicloud.com", PathStyle: true}}
	want2 := "https://obs.cn-north-4.myhuaweicloud.com/mybucket/a/b.png"
	if got := b2.publicURL("a/b.png"); got != want2 {
		t.Fatalf("路径风格 URL 错误, got %s", got)
	}
	// 自定义域名
	b3 := &Bucket{name: "mybucket", cfg: &Config{Endpoint: "https://cdn.example.com/", CustomDomain: true}}
	if got := b3.publicURL("a/b.png"); got != "https://cdn.example.com/a/b.png" {
		t.Fatalf("自定义域名 URL 错误, got %s", got)
	}
	// endpoint 末尾斜杠处理
	b4 := &Bucket{name: "mybucket", cfg: &Config{Endpoint: "https://obs.cn-north-4.myhuaweicloud.com/", PathStyle: true}}
	if got := b4.publicURL("k.png"); got != "https://obs.cn-north-4.myhuaweicloud.com/mybucket/k.png" {
		t.Fatalf("末尾斜杠处理错误, got %s", got)
	}
}

func TestBucketResolveContentType(t *testing.T) {
	b := &Bucket{name: "test", defaultCT: ""}
	cases := map[string]string{
		"a.png":     "image/png",
		"b.jpg":     "image/jpeg",
		"b.jpeg":    "image/jpeg",
		"c.pdf":     "application/pdf",
		"d.json":    "application/json",
		"e.unknown": "application/octet-stream",
	}
	for k, want := range cases {
		if got := b.resolveContentType(k); got != want {
			t.Fatalf("%s 推断类型应为 %s, got %s", k, want, got)
		}
	}
	b2 := &Bucket{name: "test", defaultCT: "image/gif"}
	if got := b2.resolveContentType("x.unknown"); got != "image/gif" {
		t.Fatalf("应优先使用桶默认类型, got %s", got)
	}
}

func TestWriteAtBuf(t *testing.T) {
	buf := &writeAtBuf{}
	if n, err := buf.WriteAt([]byte("hello"), 0); n != 5 || err != nil {
		t.Fatalf("写入失败 n=%d err=%v", n, err)
	}
	if n, err := buf.WriteAt([]byte("world"), 5); n != 5 || err != nil {
		t.Fatalf("写入失败 n=%d err=%v", n, err)
	}
	if got := string(buf.Bytes()); got != "helloworld" {
		t.Fatalf("期望 helloworld, got %s", got)
	}
	buf.WriteAt([]byte("WORLD"), 5)
	if got := string(buf.Bytes()); got != "helloWORLD" {
		t.Fatalf("覆盖写后应为 helloWORLD, got %s", got)
	}
	buf2 := &writeAtBuf{}
	buf2.WriteAt([]byte("X"), 3)
	if len(buf2.Bytes()) != 4 {
		t.Fatalf("跳跃写后长度应为 4, got %d", len(buf2.Bytes()))
	}
}

func TestWriteAtBufRejectsInvalidOffsets(t *testing.T) {
	buf := &writeAtBuf{}
	for _, off := range []int64{-1, int64(^uint(0) >> 1)} {
		if n, err := buf.WriteAt([]byte("x"), off); err == nil || n != 0 {
			t.Fatalf("WriteAt(%d) = (%d, %v), want an error and zero bytes", off, n, err)
		}
	}
}

func TestBucketOperationsRejectUnavailableClient(t *testing.T) {
	var bucket *Bucket
	if err := bucket.Check(nil); err == nil {
		t.Fatal("nil bucket Check should return an error")
	}
	if err := bucket.Upload(nil, "key", bytes.NewReader(nil), ""); err == nil {
		t.Fatal("nil bucket Upload should return an error")
	}
	if err := bucket.Delete(nil, "key"); err == nil {
		t.Fatal("nil bucket Delete should return an error")
	}

	bucket = &Bucket{name: "test", cfg: &Config{}}
	if err := bucket.Check(nil); err == nil {
		t.Fatal("bucket without client Check should return an error")
	}
	if _, err := bucket.Presign(nil, "key"); err == nil {
		t.Fatal("bucket without client Presign should return an error")
	}
}

func TestBucketHelpersAreNilSafe(t *testing.T) {
	var bucket *Bucket
	if got := bucket.Name(); got != "" {
		t.Fatalf("nil Name() = %q", got)
	}
	if bucket.IsPublicRead() {
		t.Fatal("nil bucket must not be public")
	}
	if bucket.expiresSeconds() != 3600 {
		t.Fatal("nil bucket should use default expiry")
	}
	if bucket.shouldResume(1 << 30) {
		t.Fatal("nil bucket should not select multipart upload")
	}
	if got := bucket.resolveContentType("x.png"); got != "application/octet-stream" {
		t.Fatalf("nil bucket content type = %q", got)
	}
	if err := bucket.Download(nil, "key", &writeAtBuf{}); err == nil {
		t.Fatal("nil bucket Download should return an error")
	}
	if _, err := (&writeAtWriter{}).Write([]byte("x")); err == nil {
		t.Fatal("nil writer should return an error")
	}
	var buf *writeAtBuf
	if _, err := buf.WriteAt([]byte("x"), 0); err == nil {
		t.Fatal("nil buffer should return an error")
	}
}

func TestWriteAtWriter(t *testing.T) {
	buf := &writeAtBuf{}
	aw := &writeAtWriter{w: buf}
	aw.Write([]byte("foo"))
	aw.Write([]byte("bar"))
	if got := string(buf.Bytes()); got != "foobar" {
		t.Fatalf("流式写入应为 foobar, got %s", got)
	}
}

func TestAsBytesReader(t *testing.T) {
	src := bytes.NewReader([]byte("hello"))
	r, size, err := asBytesReader(src)
	if err != nil || r != src || size != 5 {
		t.Fatalf("*bytes.Reader 应原样返回, r==src=%v size=%d err=%v", r == src, size, err)
	}
	buf := bytes.NewBufferString("world")
	r, size, err = asBytesReader(buf)
	if err != nil || size != 5 || r.Len() != 5 {
		t.Fatalf("*bytes.Buffer 转换异常 size=%d err=%v", size, err)
	}
	r, size, err = asBytesReader(bytes.NewBufferString("1234567"))
	if err != nil || size != 7 {
		t.Fatalf("普通 reader 读全异常 size=%d err=%v", size, err)
	}
}

func TestIsNotFound(t *testing.T) {
	// ObsError：Status 为字符串 "404"
	if !isNotFound(hwobs.ObsError{Status: "404", Code: "NoSuchKey"}) {
		t.Fatal("404 NoSuchKey 应判为不存在")
	}
	if !isNotFound(hwobs.ObsError{Status: "200", Code: "NoSuchBucket"}) {
		t.Fatal("NoSuchBucket 应判为不存在")
	}
	if isNotFound(hwobs.ObsError{Status: "403", Code: "AccessDenied"}) {
		t.Fatal("403 AccessDenied 不应判为不存在")
	}
	// 普通 error 走字符串匹配
	if !isNotFound(errors.New("NoSuchKey: Requested Key not found")) {
		t.Fatal("字符串 NoSuchKey 应判为不存在")
	}
	if isNotFound(errors.New("connection refused")) {
		t.Fatal("连接错误不应判为不存在")
	}
	if isNotFound(nil) {
		t.Fatal("isNotFound(nil) 应为 false")
	}
}
