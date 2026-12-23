package webui

import (
	"encoding/json"
	"image/png"
	"io/fs"
	"strings"
	"testing"
)

// TestStaticContainsIndex 封装TestStaticContainsIndex业务协调。
func TestStaticContainsIndex(t *testing.T) {
	// static、err 用于本次流程后续判断的static、err
	static, err := Static()
	if err != nil {
		t.Fatal(err)
	}
	// data、err 用于本次流程后续判断的data、err
	data, err := fs.ReadFile(static, "index.html")
	if err != nil || len(data) == 0 {
		t.Fatalf("embedded index missing: %v", err)
	}
}

// TestStaticContainsInstallableWebApp 验证生产嵌入资源包含安装清单和浏览器所需的两种图标尺寸。
func TestStaticContainsInstallableWebApp(t *testing.T) {
	// static 提供正式构建嵌入的前端文件；err 表示嵌入目录不可读。
	static, err := Static()
	if err != nil {
		t.Fatal(err)
	}
	// index 是浏览器收到的页面入口；err 表示读取入口失败。
	index, err := fs.ReadFile(static, "index.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(index), `rel="manifest" href="/static/manifest.json"`) {
		t.Fatal("embedded index does not link to the web app manifest")
	}

	// data 是供浏览器安装应用时读取的清单；err 表示清单未能从嵌入目录加载。
	data, err := fs.ReadFile(static, "manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	// manifest 只解码与安装入口、窗口及图标相关的公开字段。
	var manifest struct {
		// Name 是浏览器安装界面显示的应用名。
		Name string `json:"name"`
		// StartURL 是点击桌面图标时访问的聊天路由。
		StartURL string `json:"start_url"`
		// Display 是启动时采用的窗口模式。
		Display string `json:"display"`
		// Icons 包含浏览器可以从清单目录加载的图标。
		Icons []struct {
			// Src 是相对于清单目录的图标文件名。
			Src string `json:"src"`
			// Sizes 是声明的正方形图标像素尺寸。
			Sizes string `json:"sizes"`
		} `json:"icons"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil { // err 表示嵌入清单的 JSON 无法解析。
		t.Fatal(err)
	}
	if manifest.Name == "" || manifest.StartURL != "/app/chat" || manifest.Display != "standalone" {
		t.Fatalf("unexpected installed app name, start URL or display mode: %q, %q, %q", manifest.Name, manifest.StartURL, manifest.Display)
	}

	// requiredSizes 对照安装清单中的尺寸字符串和对应的像素边长。
	requiredSizes := map[string]int{"192x192": 192, "512x512": 512}
	// icon 是清单中供浏览器选择的一个图标。
	for _, icon := range manifest.Icons {
		// size 是当前所需图标的边长；required 表示该规格仍待验证。
		size, required := requiredSizes[icon.Sizes]
		if !required {
			continue
		}
		// file 提供实际嵌入的图标内容；err 表示图标无法加载。
		file, err := static.Open(icon.Src)
		if err != nil {
			t.Fatal(err)
		}
		// config 提供 PNG 的实际尺寸；err 表示图标不是有效的 PNG。
		config, err := png.DecodeConfig(file)
		_ = file.Close()
		if err != nil || config.Width != size || config.Height != size {
			t.Fatalf("invalid %s icon %q: %dx%d, %v", icon.Sizes, icon.Src, config.Width, config.Height, err)
		}
		delete(requiredSizes, icon.Sizes)
	}
	if len(requiredSizes) != 0 {
		t.Fatalf("missing icon sizes: %v", requiredSizes)
	}
}
