# M5-K01 四端验证码接入与统一验证契约

核对日期 2026-12-29。基线 11fa1b7（v0.1.3），Go 1.26.9，captcha-20230305 v1.1.3。
[阿里云支持矩阵](https://help.aliyun.com/zh/captcha/captcha2-0/product-overview/development-framework-description)
区分开发框架与实际运行环境。[接入流程](https://help.aliyun.com/zh/captcha/captcha2-0/user-guide/quick-start)
要求客户端产生 CaptchaVerifyParam，服务端调用 VerifyIntelligentCaptcha。以下为文档能力核对，
未开通验证场景，未接入真实供应商或签名 App。

## 能力与逐端验收计划

| 目标 | 官方支持路径、仓库接入点和限制 | 获批场景后的通过条件 |
|---|---|---|
| H5 | 官方支持 Vue 与 uni-app H5。使用 web/src/mount.ts 的 mountAliyunCaptcha；React 包装只用于 React。依赖 DOM 和脚本加载 | 在授权域名验证首次加载、取消重开、脚本阻断、重复回调与页面卸载。销毁后旧回调不提交 |
| Android | 官方原生 Java 宿主走 WebView + H5。uni-app 编译为 App 不能直接套用浏览器接入。需验证可信 WebView 桥 | 测试指定来源、错误来源、返回键、进后台及进程重建；旧页面消息不得放行 |
| iOS | 官方 Objective-C 或 Swift 宿主走 WebView + H5。拟用 WKWebView 受限桥接，当前未交付原生插件 | 实机验证导航白名单、手势返回、前后台、销毁后迟到回调及网络中断 |
| 微信小程序 | 官方支持微信专用原生插件，另有 WebView + H5。优先验证插件授权、AppID 与场景。备选 H5 须先批准业务域名和消息回传方案 | 开发者工具与真机分别核对插件可用、拒绝授权、返回取消、延迟消息、错场景拒绝。不得假设 web-view 即时返回 |

Android 与 iOS 必须先验证当前 uni-app 宿主提供的桥接能力。未具备受信宿主、控制台场景、
域名或插件资格时返回 unavailable，禁止隐式降级为无需验证。各端均需记录客户端版本、
操作系统、场景别名、脱敏结果和实际请求次数。此表不代表四端集成已通过。

## 平台桥与信任边界

以下为平台层契约草案，未改变已有前端导出。服务端根据入口和目的创建一次性挑战，
绑定会话、用途、平台、服务端场景、期限。不同用途和平台使用不同 SceneId；
同一 Kind 可对应多个业务目的，应按路由分别注入 Client，禁止由客户端任意选择。

~~~ts
type Challenge = {
  id: string
  region: 'cn' | 'sgp'
  prefix: string
  scene: string
  kind: CaptchaKind
  expiresAt: number
}
type Result =
  | { state: 'proof', id: string, param: string }
  | { state: 'cancelled' | 'unavailable' | 'failed', id: string }

interface CaptchaBridge {
  // 每次仅一个在途实例，取消后销毁监听器并丢弃迟到消息。
  run(challenge: Challenge, signal: AbortSignal): Promise<Result>
}
~~~

CaptchaKind 来自 web/src/index.ts。H5 只给当前场景配置 scenes，使用 onToken 获取原文，
onError 进入不可用，onFail 保持拒绝。不要同时绑定两个提交回调。关闭时 destroy。
原生桥只允许指定 HTTPS 来源和当前页面实例，校验挑战 ID、消息类型与会话代次；
不在 URL、持久存储、日志、埋点或错误文本中携带凭据。禁止接收客户端布尔成功标记。
小程序如需跨页回传，优先由 H5 直接提交服务端，再由宿主按绑定会话读取一次性结果。

## 服务端消费

应用按 go.mod 导入 github.com/YoFut/Aliyun-Captcha-SDK/captcha。现有公开入口为
captcha.NewClient、FrontendConfig 和 Client.Verify。前端仅接收公开配置。
本目录 Route.Verify 展示应用如何包装该端口，不要求把示例包当成稳定 SDK API 引入生产。

~~~go
// route 与 challenge 均由服务端决定，session 来自受信会话，原始 param 来自本次挑战。
err := route.Verify(ctx, challenge, session, param, claim)
if err != nil {
    return err // HTTP 边界仅返回下表的安全分类
}
// 仅允许继续当前请求；业务仍需独立授权和幂等保护。
~~~

1. 服务端通过挑战 ID 读取绑定记录，核对目的与平台，限制请求体长度和频率。不能把客户端
   提供的场景、期限、会话或目标操作直接填入示例结构体。
2. Claim 需在共享存储同一事务中重新确认挑战有效且未撤销，按挑战 ID 和全局原文摘要分别
   做唯一约束，任一冲突整笔拒绝。消费后再请求上游，超时也不返还资格。摘要保留期须覆盖
   供应商最长有效窗口和时钟偏差，未确认前不得上线自动过期策略。相同原文字节的去重
   不能识别等价重编码，仍依赖供应商核验及一次性挑战。测试内存表仅验证接口语义。
3. SDK 默认超时 5 秒，示例再叠加调用方截止时间和挑战期限。只有 HTTP 200、Success 为真、
   Code 为 Success、VerifyResult 为真且上下文有效才允许继续。并发取消时在业务提交前复核会话。
4. 失败后用户主动发起全新挑战；网络不明时不能重复使用凭据。不得把通过结果保存为通用登录许可。

| 错误 | 外部处理 |
|---|---|
| ErrInput、ErrRejected、ErrReplay | 拒绝并重新挑战，不泄露具体关联信息 |
| context.Canceled、DeadlineExceeded | 结束本次流程，不继续受保护业务 |
| ErrConfig、ErrUnavailable、ErrTransport、ErrService 及未识别错误 | 暂不可用，记录脱敏分类，禁止默认放行 |

在仓库根运行 `go build ./...`、`go vet ./...`、`go test -count=1 ./...`。
单独复核用 `go test -count=1 -v ./example/bridge`。TestFailClosed 覆盖错场景、错会话、
过期、取消、存储异常、超时、业务拒绝及跨挑战重放；TestConcurrent 的 16 个并发请求
仅一个上游调用和一个通过；TestExpiry 验证调用方期限及已消费挑战不可复用。
仍需共享存储并发故障注入、平台实机和真实供应商联调及人工安全评审。
