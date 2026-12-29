// Package bridge 演示四端共用的服务端适配边界。由业务层解析可信挑战，再调用 Verify。
// 不读环境变量，不存储凭据，不实现具体业务授权。
package bridge

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"time"

	"github.com/YoFut/Aliyun-Captcha-SDK/captcha"
)

// Claim 必须在一次事务内同时消费挑战和凭据摘要，任一重复返回 false，故障返回错误。
// 摘要在所有场景间共享，存留时间应覆盖供应商凭据的完整有效期及容差。
type Claim func(ctx context.Context, challenge string, digest [32]byte) (bool, error)

// Route 仅由可信服务端配置，按已认证平台和业务目的选择。
type Route struct {
	Client *captcha.Client
	Kind   captcha.Kind
	Scene  string
}

// Challenge 来自服务端存储，ID 必须全局唯一并绑定调用会话，不能直接反序列化客户端请求。
type Challenge struct {
	ID, Session, Scene string
	Expires            time.Time
}

var (
	ErrReplay      = errors.New("挑战或凭据已使用")
	ErrUnavailable = errors.New("挑战存储不可用")
)

// Verify 校验服务端挑战并原样转发凭据。仅返回 nil 时允许继续同一业务请求。
// session 由服务端会话解析。调用失败后不回收已消费的挑战。
func (r Route) Verify(ctx context.Context, c Challenge, session, proof string, claim Claim) error {
	if ctx == nil || r.Client == nil || claim == nil || r.Scene == "" ||
		r.Client.FrontendConfig().Scenes[r.Kind] != r.Scene {
		return captcha.ErrConfig
	}
	if c.ID == "" || session == "" || session != c.Session || c.Scene != r.Scene ||
		!time.Now().Before(c.Expires) || strings.TrimSpace(proof) == "" || proof != strings.TrimSpace(proof) {
		return captcha.ErrInput
	}
	ctx, cancel := context.WithDeadline(ctx, c.Expires)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	ok, err := claim(ctx, c.ID, sha256.Sum256([]byte(proof)))
	if err != nil {
		return ErrUnavailable
	}
	if !ok {
		return ErrReplay
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := r.Client.Verify(ctx, r.Kind, proof); err != nil {
		return err
	}
	return ctx.Err()
}
