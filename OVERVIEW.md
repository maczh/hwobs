# 华为云 OBS MGIN 插件 — 开发概述

## 目标
参考七牛 Kodo、阿里云 OSS 插件，开发华为云 OBS 的 MGIN 插件，保持四者（s3 / kodo / oss / obs）API 形态一致。

## 交付物
仓库目录：`obs/`

| 文件 | 说明 |
| --- | --- |
| `go.mod` / `go.sum` | 模块 `github.com/maczh/obs`，依赖 `huaweicloud-sdk-go-obs v3.26.6+incompatible` |
| `config.go` | 配置结构（accessKey/secretKey/securityToken/endpoint/region/pathStyle/customDomain/maxRetryCount/presignExpiry/partSize/resumeThreshold/singleBucket/public/buckets） |
| `client.go` | `obsClient` 单例 + `Bucket`，实现 `mgin.MginPlugin` 接口及全部存储操作 |
| `client_test.go` | 10 个纯逻辑测试，全部 PASS |
| `README.md` | 安装、配置、使用、寻址对照、方法一览、已知限制 |

## API 形态（与 s3 / kodo / oss 完全对齐）
```
obs.NewOBS() / obs.GetOBS()
.Default() / .Get(name)
Bucket: Check / Put / Upload / UploadBytes
        Download / DownloadBytes / Delete / Exists / List
        Presign / PresignUpload / UploadMultipart
```

## 关键决策与华为云适配
1. **endpoint 必填**：形如 `https://obs.cn-north-4.myhuaweicloud.com`；region 自动推断规则与阿里云不同——取 host **第二段**（`obs.<region>.myhuaweicloud.com`），而阿里云是取第一段去 `oss-` 前缀
2. **公共读 vs 私有**：`public` 控制 `Presign`——公共读直接拼公开 URL，私有桶调 `CreateSignedUrl`
3. **分片上传手动编排**：SDK 的 `UploadFile` 只接受文件路径，为支持 `io.Reader` 故手动编排 `InitiateMultipartUpload → UploadPart → CompleteMultipartUpload`，异常时 `AbortMultipartUpload` 清理碎片
4. **复用流式下载**：与 kodo/oss 一致，用 `writeAtWriter` 把 `io.WriterAt` 适配为 `io.Writer`
5. **包名冲突**：本插件包名 `obs`，SDK 用别名 `hwobs` 导入

## 本轮踩到的两个 SDK 陷阱（均已解决）
1. **`configurer` 是未导出类型**：`obs.New(ak, sk, ep, configurers ...configurer)` 的配置器类型不可见，外部包**无法**声明 `[]hwobs.configurer` 切片。解法：按「是否有 securityToken」分两路调用 `New`，每路传齐其余选项（`WithMaxRetryCount` / `WithPathStyle` / `WithCustomDomainName`）
2. **Input 多为嵌套匿名字段**：`PutObjectInput{PutObjectBasicInput; Body}`、`ListObjectsInput{ListObjsInput; Bucket}` 等，`Bucket/Key/ContentType/ContentLength` 分处不同层级。Go 不允许跨层字面量初始化，故统一采用**先创建再赋值**（`input.Bucket = x`），嵌入字段可提升访问
3. **`ObsError.Error()` 是值接收者**：`errors.As` 需按值断言 `var e hwobs.ObsError`；且状态码字段是 `Status string`（"404"）而非 int

## 四插件能力对照
| 维度 | 七牛 Kodo | 阿里云 OSS | 华为云 OBS |
| --- | --- | --- | --- |
| 定位方式 | 每桶 `domain` | 全局 `endpoint` | 全局 `endpoint` |
| 上下文 ctx | 部分不支持 | 全支持 | **不支持** |
| 上传预签名 | upToken | 预签名 URL | 预签名 URL |
| 下载 | HTTP 拉 domain | SDK 直读 | SDK 直读 |
| 分片上传 | `ResumeUploader` | `Uploader.UploadFrom` | 手动编排 |
| 临时凭证 | 不支持 | STS `securityToken` | `securityToken` |

## 验证结果
- `go vet ./...` / `go build ./...` 通过
- `go test ./...`：10/10 PASS（region 推断、预签名秒数兜底、三种寻址 URL、内容类型推断、WriteAt 缓冲、流式写入、reader 规整、`ObsError` 404 判定）

## 工程经验（连续两轮零试错）
- 编码前用 `go doc` 逐个核对 Client 方法、Input/Output 字段、错误类型、常量名
- 特别留意：**未导出类型**、**嵌套匿名字段**、**值/指针接收者**这三类易错点

## 已知限制
- OBS Go SDK 方法不接受 `context.Context`，插件方法保留 `ctx` 仅为接口对齐，不响应取消
- `ListObjects` 不返回 ContentType，`ObjectInfo.ContentType` 恒为空
- 未知长度 `io.Reader` 上传会先读全到内存
- 当前环境需 `GOPROXY=https://goproxy.cn,direct`
