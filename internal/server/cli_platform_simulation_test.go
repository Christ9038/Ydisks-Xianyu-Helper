package server

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	apikeyapp "xianyu-go/internal/application/apikey"
	"xianyu-go/internal/automation"
	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop/mtopsim"
	"xianyu-go/internal/ydcli"
)

// 模拟平台使用的虚构卖家与本地账号标识。
const (
	cliSimSeller  = "2200000001"
	cliSimAccount = "cli-sim"
)

// cliSimulation 是“真实命令行 → 真实路由 → 真实 MTOP 客户端 → 进程内模拟平台”的测试链路。
type cliSimulation struct {
	// gateway 是模拟平台状态。
	gateway *mtopsim.Gateway
	// server 是被测服务器，供个别用例替换应用端口。
	server *Server
	// env 是命令行读取的环境变量。
	env map[string]string
	// item 是模拟平台上的在售商品标识。
	item string
	// image 是发布命令使用的本地 PNG 附件。
	image string
	// syncBody 是商品全量同步命令使用的请求体文件。
	syncBody string
}

// newCLISimulation 装配带自动化中心的测试服务器、全运营令牌与模拟平台账号。
func newCLISimulation(t *testing.T, target serverDialectTarget) *cliSimulation {
	t.Helper()
	// gateway 是本用例独占的模拟平台。
	gateway := mtopsim.New()
	// srv、store 是接入模拟平台的目标方言测试服务器。
	srv, store := target.newServer(t, func(store *db.Store) *automation.Center {
		return automation.NewWithDependencies(store, nil, nil, automation.CenterDependencies{MTop: gateway.Client(), AccountTaskClient: gateway.Client()})
	})
	// ctx 是夹具写入上下文。
	ctx := context.Background()
	// admin、err 是账号与令牌归属用户。
	admin, err := store.Users.GetAdmin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// err 是保存模拟账号凭证的错误。
	if err := store.Cookies.Save(ctx, cliSimAccount, gateway.AddAccount(cliSimSeller, "模拟卖家"), admin.ID); err != nil {
		t.Fatal(err)
	}
	// item 是模拟平台上的在售商品。
	item := gateway.AddItemWithStock(cliSimSeller, "模拟商品", "9.90", 3)
	setTestMTop(srv, gateway.Client())
	// token 是虚构的全运营访问令牌。
	token := apikeyapp.TokenPrefix + "cli-simulation-fake-material"
	// now 是签发时间。
	now := time.Now().Unix()
	// scopes 是本链路需要的全部权限。
	scopes := []string{apikeyapp.ScopeItemsRead, apikeyapp.ScopeItemsPublish, apikeyapp.ScopeItemsUnpublish, apikeyapp.ScopeAutomationRead, apikeyapp.ScopeAutomationManage, apikeyapp.ScopeChatSend}
	// err 是写入令牌的错误。
	if err := store.APIAccessTokens.Create(ctx, db.APIAccessToken{ID: "cli-sim", UserID: admin.ID, Name: "cli", TokenHash: apikeyapp.HashToken(token), Prefix: token[:len(apikeyapp.TokenPrefix)+4], Scopes: scopes, CreatedAt: now, ExpiresAt: now + 3600}); err != nil {
		t.Fatal(err)
	}
	// server 是监听本机的 HTTP 服务。
	server := httptest.NewServer(srv.Router())
	t.Cleanup(server.Close)
	// encoded 是最小可解码的发布图片。
	var encoded bytes.Buffer
	// err 是编码图片的错误。
	if err := png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 800, 800))); err != nil {
		t.Fatal(err)
	}
	// path 是图片落盘位置。
	path := filepath.Join(t.TempDir(), "item.png")
	// err 是写入图片的错误。
	if err := os.WriteFile(path, encoded.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	// syncBody 是同步请求体落盘位置。
	syncBody := filepath.Join(t.TempDir(), "sync.json")
	// err 是写入请求体的错误。
	if err := os.WriteFile(syncBody, []byte(`{"cookie_id":"`+cliSimAccount+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return &cliSimulation{gateway: gateway, server: srv, item: item, image: path, syncBody: syncBody, env: map[string]string{
		ydcli.EnvURL: server.URL, ydcli.EnvToken: token, ydcli.EnvConfig: filepath.Join(t.TempDir(), "none.json"),
	}}
}

// run 清空平台调用记录后执行一条命令，返回退出码、输出文本与本条命令引发的 MTOP 调用次数。
func (s *cliSimulation) run(t *testing.T, args ...string) (int, string, int) {
	t.Helper()
	s.gateway.ResetCalls()
	return s.runKeepingCalls(t, args...)
}

// runKeepingCalls 执行一条命令但保留平台调用记录，用于观察后台任务期间的查询。
func (s *cliSimulation) runKeepingCalls(t *testing.T, args ...string) (int, string, int) {
	t.Helper()
	// stdout、stderr 捕获命令输出。
	var stdout, stderr bytes.Buffer
	// code 是命令退出码。
	code := ydcli.Run(context.Background(), args, ydcli.Environment{
		Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
		Getenv: func(name string) string { return s.env[name] },
	})
	// output 是合并后的输出。
	output := stdout.String() + stderr.String()
	if strings.Contains(output, s.env[ydcli.EnvToken]) {
		t.Fatalf("输出泄露访问令牌: %v", args)
	}
	return code, output, len(s.gateway.CallSequence())
}

// platformCommands 返回会请求闲鱼的命令行操作及正常情况下的单次请求上限。
func (s *cliSimulation) platformCommands() []struct {
	name    string
	args    []string
	maximum int
} {
	return []struct {
		name    string
		args    []string
		maximum int
	}{
		{"类目推荐", []string{"items", "category", "--cookie_id", cliSimAccount, "--keyword", "手机"}, 1},
		{"下架", []string{"items", "unpublish", cliSimAccount, s.item, "--yes"}, 1},
		{"发布", []string{"items", "publish", "--field", "cookie_id=" + cliSimAccount, "--field", "title=t", "--field", "description=d",
			"--field", "price=9.9", "--field", "original_price=19.9", "--field", "quantity=1", "--field", "postage_mode=free",
			"--field", "postage=0", "--attach", "images=" + s.image, "--yes"}, 3},
		{"擦亮", []string{"automation", "tasks", "run", cliSimAccount, "--task_type", "auto_polish", "--yes"}, 2},
		{"商品全量同步", []string{"api", "POST", "/api/v1/items/get-all-from-account", "--file", s.syncBody, "--yes"}, 1},
	}
}

// TestMultiDB_CLIPlatformSimulationSuccess 验证正常平台下每条命令成功且请求次数有界。
func TestMultiDB_CLIPlatformSimulationSuccess(t *testing.T) {
	// target 是当前数据库方言。
	for _, target := range serverDialectTargets(t) {
		// index 是命令下标。
		for index, template := range (&cliSimulation{}).platformCommands() {
			t.Run(target.name+"/"+template.name, func(t *testing.T) {
				// simulation 是本子用例独占的链路。
				simulation := newCLISimulation(t, target)
				// command 是当前命令。
				command := simulation.platformCommands()[index]
				// code、output、calls 是执行结果。
				code, output, calls := simulation.run(t, command.args...)
				if code != ydcli.ExitOK || calls < 1 || calls > command.maximum {
					t.Fatalf("exit=%d mtop=%d 输出=%s", code, calls, output)
				}
			})
		}
	}
}

// TestMultiDB_CLIPlatformSimulationStopsOnBlock 验证风控与会话失效时命令行以退出码 4 要求停止，
// 且单条命令不会在平台拒绝后继续重试请求。
func TestMultiDB_CLIPlatformSimulationStopsOnBlock(t *testing.T) {
	// blocks 是两种必须停止的平台状态。
	blocks := map[string]func(*mtopsim.Gateway){
		"风控":   func(gateway *mtopsim.Gateway) { gateway.SetRiskControl(cliSimSeller, true) },
		"会话失效": func(gateway *mtopsim.Gateway) { gateway.ExpireSession(cliSimSeller) },
	}
	// target 是当前数据库方言。
	for _, target := range serverDialectTargets(t) {
		// blockName、apply 是当前平台状态。
		for blockName, apply := range blocks {
			// index 是命令下标。
			for index, template := range (&cliSimulation{}).platformCommands() {
				t.Run(target.name+"/"+blockName+"/"+template.name, func(t *testing.T) {
					// simulation 是本子用例独占的链路。
					simulation := newCLISimulation(t, target)
					apply(simulation.gateway)
					// command 是当前命令。
					command := simulation.platformCommands()[index]
					// code、output、calls 是执行结果。
					code, output, calls := simulation.run(t, command.args...)
					if code != ydcli.ExitStop || calls > command.maximum {
						t.Fatalf("exit=%d mtop=%d 输出=%s", code, calls, output)
					}
					if strings.Contains(output, "unb=") || strings.Contains(output, "_m_h5_tk") {
						t.Fatalf("输出泄露平台凭证: %s", output)
					}
				})
			}
		}
	}
}

// TestMultiDB_CLIPlatformSimulationExpiredSessionStaysQuiet 验证会话失效后账号任务的再次执行不再请求平台。
func TestMultiDB_CLIPlatformSimulationExpiredSessionStaysQuiet(t *testing.T) {
	// target 是当前数据库方言。
	for _, target := range serverDialectTargets(t) {
		t.Run(target.name, func(t *testing.T) {
			// simulation 是独占链路。
			simulation := newCLISimulation(t, target)
			simulation.gateway.ExpireSession(cliSimSeller)
			// polish 是擦亮命令。
			polish := []string{"automation", "tasks", "run", cliSimAccount, "--task_type", "auto_polish", "--yes"}
			// code、output 是首次执行结果。
			if code, output, _ := simulation.run(t, polish...); code != ydcli.ExitStop {
				t.Fatalf("首次 exit=%d %s", code, output)
			}
			// code、output、calls 是第二次执行结果。
			code, output, calls := simulation.run(t, polish...)
			if code != ydcli.ExitStop || calls != 0 {
				t.Fatalf("再次执行 exit=%d mtop=%d %s", code, calls, output)
			}
		})
	}
}

// jsonStringField 从命令输出中提取首个字符串字段值，缺失时返回空串。
func jsonStringField(output, name string) string {
	// _、rest、found 是字段名之后的内容。
	_, rest, found := strings.Cut(output, `"`+name+`":`)
	if !found {
		return ""
	}
	_, rest, _ = strings.Cut(rest, `"`)
	// value 是引号内的取值。
	value, _, _ := strings.Cut(rest, `"`)
	return value
}
