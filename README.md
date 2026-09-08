# mgin obs 插件

华为云 OBS（Object Storage Service）对象存储插件（huaweicloud-sdk-go-obs v3），提供上传/下载/删除/列举/预签名/分片上传等操作，支持多桶、公共读/私有桶、临时访问密钥。

与 `mgin/kodo`、`mgin/alioss`、`mgin/s3` 插件保持一致的 API 形态，便于在不同对象存储之间切换；针对华为云的特性做了以下适配：

- 通过 **endpoint**（如 `https://obs.cn-north-4.myhuaweicloud.com`）定位服务，**必填**
- region 可从 endpoint 自动推断，也支持显式配置
- 桶区分**公共读**与**私有**（`public`）：公共读桶 `Presign` 直接拼公开 URL，私有桶返回签名 URL
- 支持**临时访问密钥**（`securityToken`）
- 支持虚拟托管 / 路径风格 / 自定义域名三种寻址方式
- 大文件自动选用**分片上传**（手动编排 InitiateMultipartUpload → UploadPart → CompleteMultipartUpload，异常自动中止）
- 下载由 SDK 内部签名，私有桶无需额外生成凭证即可直读

## 安装

```
go get github.com/maczh/hwobs
```

### 挂载

```go
app.MGin.UsePlugin("hwobs", hwobs.NewOBS())
```


## 配置

在 `go.config.used` 中加入 `hwobs`，配置范例：

```yaml
go:
  obs:
    accessKey: your-access-key             #华为云 AK
    secretKey: your-secret-key             #华为云 SK
    # securityToken: your-security-token   #可选，临时访问密钥的 SecurityToken
    endpoint: https://obs.cn-north-4.myhuaweicloud.com  #地域节点，必填
    # region: cn-north-4                   #区域，留空自动从 endpoint 推断
    # pathStyle: false                     #路径风格寻址，默认虚拟托管
    # customDomain: false                  #endpoint 是否为自定义域名
    # maxRetryCount: 3                     #重试次数，默认 3
    presignExpiry: 3600                    #预签名 URL 有效期，秒，默认 3600
    # partSize: 5242880                    #分片上传单片字节数，默认 5MB
    # resumeThreshold: 0                   #超过该字节数启用分片上传，<=0 走默认 100MB
    singleBucket: mybucket                #单桶模式桶名
    public: false                          #单桶模式是否公共读，默认 false（私有桶）
    # buckets:                              #多桶模式
    #   - name: public
    #     public: true
    #   - name: private
    #     public: false
    #     defaultContentType: application/octet-stream
```

> **endpoint 必填**：形如 `https://obs.cn-north-4.myhuaweicloud.com`。使用自定义域名时请同时开启 `customDomain: true` 并显式配置 `region`。

## 使用

```go
o := hwobs.GetOBS()
if o != nil {
    b := o.Default()                     //默认桶
    b := o.Get("private")                //指定桶
    _ = b.Upload(ctx, "users/1.png", data, "image/png")

    data, err := b.DownloadBytes(ctx, "users/1.png")
    url, err := b.Presign(ctx, "users/1.png")               //公共读=公开 URL，私有=签名 URL
    url, err := b.PresignUpload(ctx, "users/1.png")         //客户端直传 URL
    etag, err := b.UploadMultipart(ctx, "big.zip", "application/zip", reader, 0)
}
```

## 寻址方式对照

| 配置 | URL 形态 |
| ---- | -------- |
| 默认（虚拟托管） | `https://bucket.obs.cn-north-4.myhuaweicloud.com/key` |
| `pathStyle: true` | `https://obs.cn-north-4.myhuaweicloud.com/bucket/key` |
| `customDomain: true` | `https://cdn.example.com/key`（域名已映射桶） |

## Bucket 方法一览

| 方法 | 说明 |
| ---- | ---- |
| `Check(ctx)` | HeadBucket 探活 |
| `Put/Upload` | 上传（按大小自动选简单/分片） |
| `UploadBytes` | 上传字节切片 |
| `Download` | 下载到 `io.WriterAt`（流式，不占额外内存） |
| `DownloadBytes` | 下载完整字节切片 |
| `Delete` | 删除，不存在不报错 |
| `Exists` | 判断是否存在（HeadObject） |
| `List` | 列举对象（前缀过滤） |
| `Presign` | 下载预签名（公共读=公开 URL，私有=签名 URL） |
| `PresignUpload` | 上传预签名 URL（客户端直传） |
| `UploadMultipart` | 分片上传，返回 ETag |

## 已知限制

- **OBS Go SDK 的方法不接受 `context.Context`**：本插件方法签名保留 `ctx` 仅为对齐接口，实际调用不响应 ctx 取消
- OBS 的 `ListObjects` 接口不返回 ContentType，`List` 结果的 `ObjectInfo.ContentType` 恒为空；如需获取可另行调用 `HeadObject`
- 未知长度的 `io.Reader` 上传会先读全到内存；超大文件建议使用文件路径 + `UploadFile` 扩展
