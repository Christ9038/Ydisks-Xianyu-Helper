package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	chatapp "xianyu-go/internal/application/chat"
	"xianyu-go/internal/xianyu/mtop/mtopsim"
	"xianyu-go/internal/ydcli"
)

// writeFixture 在临时目录写入夹具文件并返回路径。
func writeFixture(t *testing.T, name string, data []byte) string {
	t.Helper()
	// path 是夹具路径。
	path := filepath.Join(t.TempDir(), name)
	// err 是写入错误。
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestMultiDB_CLIChatSend 验证命令行发送消息的成功路径只调用一次发送端口。
func TestMultiDB_CLIChatSend(t *testing.T) {
	// target 是当前数据库方言。
	for _, target := range serverDialectTargets(t) {
		t.Run(target.name, func(t *testing.T) {
			// simulation 是独占链路。
			simulation := newCLISimulation(t, target)
			// port 是可发送的聊天端口替身。
			port := &chatHandlerCoveragePort{sendingAvailable: true, ownsAccountResult: true,
				sendTextResult: &chatapp.Message{AccountID: cliSimAccount, ChatID: "chat-1", MessageKey: "message-1", Content: "您好"}}
			simulation.server.applications.chat = port
			// code、output 是执行结果。
			code, output, _ := simulation.run(t, "chat", "send", "--account_id", cliSimAccount, "--chat_id", "chat-1", "--peer_user_id", "buyer-1", "--text", "您好", "--yes")
			if code != ydcli.ExitOK || !strings.Contains(output, "message-1") {
				t.Fatalf("exit=%d %s", code, output)
			}
		})
	}
}

// TestMultiDB_CLIBatchStartAndRetryFailed 验证批量铺货经命令行预检、启动，首次被平台拒绝后重试成功。
func TestMultiDB_CLIBatchStartAndRetryFailed(t *testing.T) {
	// target 是当前数据库方言。
	for _, target := range serverDialectTargets(t) {
		t.Run(target.name, func(t *testing.T) {
			// simulation 是独占链路。
			simulation := newCLISimulation(t, target)
			// table 是单行商品表。
			table := writeFixture(t, "products.csv", []byte("账号ID,标题,价格,库存,图片,邮费模式\n"+cliSimAccount+",批量商品,12.50,5,img/a.png,包邮\n"))
			// archive 是图片压缩包。
			var archive bytes.Buffer
			// writer 写入压缩包。
			writer := zip.NewWriter(&archive)
			// entry、err 是图片条目。
			entry, err := writer.Create("img/a.png")
			if err != nil {
				t.Fatal(err)
			}
			_, _ = entry.Write(minimalPNG)
			// err 是关闭压缩包错误。
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			// code、output 是预检结果。
			code, output, _ := simulation.run(t, "items", "batch", "preview", "--field", "default_cookie_id="+cliSimAccount,
				"--field", "fallback_category_id=5001", "--field", "fallback_category_name=虚拟商品", "--field", "fallback_channel_category_id=6001",
				"--attach", "file="+table, "--attach", "images_zip="+writeFixture(t, "images.zip", archive.Bytes()))
			// previewID 是预检批次标识。
			previewID := jsonStringField(output, "preview_id")
			if code != ydcli.ExitOK || previewID == "" || !strings.Contains(strings.ReplaceAll(output, " ", ""), `"valid":1`) {
				t.Fatalf("预检 exit=%d %s", code, output)
			}
			// 平台明确返回库存权限缺失时结果确定，批次允许重试；其他发布错误按结果未知禁止重试。
			simulation.gateway.InjectFault(mtopsim.APIPublish, mtopsim.Fault{Ret: []string{"FAIL_BIZ_PERMISSION::账号没有库存发布权限"}})
			// await 轮询批次直到进入指定终态。
			await := func(want string) {
				t.Helper()
				// latest 是最近一次查询输出。
				var latest string
				// deadline 是等待上限。
				for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
					// result、text 是查询结果。
					result, text, _ := simulation.runKeepingCalls(t, "items", "batch", "get", previewID)
					latest = text
					// batch 只读取批次级状态，避免与明细行状态混淆。
					var batch struct{ Status string }
					if result == ydcli.ExitOK && json.Unmarshal([]byte(text), &batch) == nil && batch.Status == want {
						return
					}
				}
				t.Fatalf("批次未进入 %s: %s", want, latest)
			}
			// code、output 是启动结果。
			code, output, _ = simulation.run(t, "items", "batch", "start", "--file", writeFixture(t, "start.json", []byte(`{"preview_id":"`+previewID+`"}`)), "--yes")
			if code != ydcli.ExitOK {
				t.Fatalf("启动 exit=%d %s", code, output)
			}
			await("failed")
			// code、output 是重试结果。
			code, output, _ = simulation.run(t, "items", "batch", "retry-failed", previewID, "--yes")
			if code != ydcli.ExitOK {
				t.Fatalf("重试 exit=%d %s", code, output)
			}
			await("completed")
		})
	}
}

// TestMultiDB_CLIPublishPostageMode 验证无法识别的邮费模式在请求平台之前被拒绝，同义写法按包邮发布。
func TestMultiDB_CLIPublishPostageMode(t *testing.T) {
	// target 是当前数据库方言。
	for _, target := range serverDialectTargets(t) {
		t.Run(target.name, func(t *testing.T) {
			// simulation 是独占链路。
			simulation := newCLISimulation(t, target)
			// publish 构造指定邮费模式的发布命令。
			publish := func(mode string) []string {
				// args 是平台命令表中的发布命令。
				args := append([]string(nil), simulation.platformCommands()[2].args...)
				// index 是参数下标。
				for index := range args {
					if args[index] == "postage_mode=free" {
						args[index] = "postage_mode=" + mode
					}
				}
				return args
			}
			// code、output、calls 是错误取值的执行结果。
			code, output, calls := simulation.run(t, publish("free_post")...)
			if code != ydcli.ExitFailure || calls != 0 || !strings.Contains(output, "邮费模式") {
				t.Fatalf("exit=%d mtop=%d %s", code, calls, output)
			}
			// code、output 是同义写法的执行结果。
			if code, output, _ := simulation.run(t, publish("包邮")...); code != ydcli.ExitOK {
				t.Fatalf("exit=%d %s", code, output)
			}
		})
	}
}
