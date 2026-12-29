// 四端适配示例的离线回归。运行 go test ./example/bridge，仅使用内存替身。
package bridge

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/YoFut/Aliyun-Captcha-SDK/captcha"
	sdk "github.com/alibabacloud-go/captcha-20230305/client"
	"github.com/alibabacloud-go/tea/dara"
)

type upstream struct{ calls atomic.Int32 }

// VerifyIntelligentCaptchaWithContext 按固定合成凭据返回成功、业务拒绝或超时。
func (u *upstream) VerifyIntelligentCaptchaWithContext(ctx context.Context, r *sdk.VerifyIntelligentCaptchaRequest, _ *dara.RuntimeOptions) (*sdk.VerifyIntelligentCaptchaResponse, error) {
	u.calls.Add(1)
	if dara.StringValue(r.SceneId) != "demo" {
		return nil, errors.New("场景错误")
	}
	proof := dara.StringValue(r.CaptchaVerifyParam)
	if proof == "timeout" {
		return nil, context.DeadlineExceeded
	}
	if proof == "cancel" {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return &sdk.VerifyIntelligentCaptchaResponse{StatusCode: dara.Int32(200),
		Body: &sdk.VerifyIntelligentCaptchaResponseBody{Code: dara.String("Success"), Success: dara.Bool(true),
			Result: &sdk.VerifyIntelligentCaptchaResponseBodyResult{VerifyResult: dara.Bool(proof == "ok")}}}, nil
}

// memory 仅模拟单进程原子消费，不能替代生产共享存储。
func memory() Claim {
	var mu sync.Mutex
	ids := map[string]bool{}
	used := map[[32]byte]bool{}
	return func(_ context.Context, id string, d [32]byte) (bool, error) {
		mu.Lock()
		defer mu.Unlock()
		if ids[id] || used[d] {
			return false, nil
		}
		ids[id], used[d] = true, true
		return true, nil
	}
}

// fixture 以服务端固定配置和调用替身构造未过期挑战。
func fixture(t *testing.T) (Route, Challenge, *upstream) {
	u := &upstream{}
	config := captcha.Config{Prefix: "prefix", Scenes: map[captcha.Kind]string{captcha.Slider: "demo"}}
	client, err := captcha.NewClient(captcha.WithConfig(config), captcha.WithClient(u))
	if err != nil {
		t.Fatal(err)
	}
	return Route{client, captcha.Slider, "demo"}, Challenge{"id", "session", "demo", time.Now().Add(time.Minute)}, u
}

// TestFailClosed 校验错误场景、跨会话、取消、重复及未知结果均不能放行。
func TestFailClosed(t *testing.T) {
	r, c, u := fixture(t)
	ctx := context.Background()
	claim := memory()
	verify := func(got, want error) {
		t.Helper()
		if !errors.Is(got, want) {
			t.Fatalf("分类不符，预期 %v", want)
		}
	}
	bad := c
	bad.Scene = "other"
	verify(r.Verify(ctx, bad, "session", "ok", claim), captcha.ErrInput)
	verify(r.Verify(ctx, c, "other", "ok", claim), captcha.ErrInput)
	bad = c
	bad.Expires = time.Now().Add(-time.Second)
	verify(r.Verify(ctx, bad, "session", "ok", claim), captcha.ErrInput)
	stopped, stop := context.WithCancel(ctx)
	stop()
	verify(r.Verify(stopped, c, "session", "ok", claim), context.Canceled)
	verify(r.Verify(ctx, c, "session", "ok", func(context.Context, string, [32]byte) (bool, error) { return false, errors.New("不可用") }), ErrUnavailable)
	wrong := r
	wrong.Scene = "other"
	verify(wrong.Verify(ctx, c, "session", "ok", claim), captcha.ErrConfig)
	if u.calls.Load() != 0 {
		t.Fatal("本地拒绝仍请求上游")
	}
	verify(r.Verify(ctx, c, "session", "timeout", claim), captcha.ErrTransport)
	verify(r.Verify(ctx, c, "session", "ok", claim), ErrReplay)
	c.ID = "next"
	verify(r.Verify(ctx, c, "session", "timeout", claim), ErrReplay)
	verify(r.Verify(ctx, c, "session", "reject", claim), captcha.ErrRejected)
	c.ID = "last"
	verify(r.Verify(ctx, c, "session", "ok", claim), nil)
	c.ID = "again"
	verify(r.Verify(ctx, c, "session", "ok", claim), ErrReplay)
	if u.calls.Load() != 3 {
		t.Fatal("上游调用数错误")
	}
}

// TestConcurrent 相同凭据竞争时只允许一次验证。
func TestConcurrent(t *testing.T) {
	r, c, u := fixture(t)
	claim := memory()
	results := make(chan error, 16)
	for range 16 {
		go func() { results <- r.Verify(context.Background(), c, "session", "ok", claim) }()
	}
	passed := 0
	for range 16 {
		err := <-results
		if err == nil {
			passed++
		} else if !errors.Is(err, ErrReplay) {
			t.Fatal(err)
		}
	}
	if passed != 1 || u.calls.Load() != 1 {
		t.Fatal("重复通过")
	}
}

// TestExpiry 保证上游等待跨过挑战期限不会放行，也不能重用旧挑战。
func TestExpiry(t *testing.T) {
	r, c, _ := fixture(t)
	claim := memory()
	short, stop := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer stop()
	err := r.Verify(short, c, "session", "cancel", claim)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("超时分类丢失")
	}
	if !errors.Is(r.Verify(context.Background(), c, "session", "ok", claim), ErrReplay) {
		t.Fatal("过期请求被重用")
	}
}
