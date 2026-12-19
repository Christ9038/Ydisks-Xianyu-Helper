package auth

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"xianyu-go/internal/ydcli"
)

// skillAPIRow 匹配运营 Skill 接口表中的一行：方法、路径和权限。
var skillAPIRow = regexp.MustCompile("(?m)^\\| (GET|POST|PUT|DELETE) \\| `([^`]+)` \\| `([^`]+)` \\|$")

// pathParameter 匹配路径参数占位符。
var pathParameter = regexp.MustCompile(`\{[^}]+\}`)

// TestSkillDocumentedAPIsAreAllowed 验证 Skill 列出的接口存在于 OpenAPI，且权限与令牌映射一致。
func TestSkillDocumentedAPIsAreAllowed(t *testing.T) {
	// document、documentErr 是 Skill 命令参考。
	document, documentErr := os.ReadFile("../../skills/ydxianyu-operator/references/commands.md")
	// specification、specificationErr 是接口契约。
	specification, specificationErr := os.ReadFile("../../api/openapi.yaml")
	if documentErr != nil || specificationErr != nil {
		t.Fatal(documentErr, specificationErr)
	}
	// operations 记录契约中的“方法 路径”，路径参数名统一抹除。
	operations := map[string]bool{}
	// current 是正在解析的路径。
	current := ""
	// line 是契约的一行。
	for _, line := range strings.Split(string(specification), "\n") {
		if strings.HasPrefix(line, `  "/`) || strings.HasPrefix(line, "  /") {
			current = pathParameter.ReplaceAllString(strings.Trim(line, ` ":`), "{}")
		} else if strings.HasPrefix(line, "    ") && !strings.HasPrefix(line, "     ") {
			operations[strings.ToUpper(strings.Trim(line, " :"))+" "+current] = true
		}
	}
	// rows 是 Skill 接口表。
	rows := skillAPIRow.FindAllStringSubmatch(string(document), -1)
	if len(rows) == 0 {
		t.Fatal("命令参考缺少接口表")
	}
	// row 是一条文档接口。
	for _, row := range rows {
		if !operations[row[1]+" "+pathParameter.ReplaceAllString(row[2], "{}")] {
			t.Errorf("OpenAPI 中没有 %s %s", row[1], row[2])
		}
		// scope、allowed 是令牌映射结果。
		scope, allowed := requiredAPIKeyScope(row[1], pathParameter.ReplaceAllString(row[2], "1"))
		if !allowed || scope != row[3] {
			t.Errorf("%s %s 实际权限 %q(%v)，文档写 %q", row[1], row[2], scope, allowed, row[3])
		}
	}
}

// TestEveryTokenRouteHasCLICoverage 保证令牌可调用的每个接口都有专用命令或列在 Skill 的接口表里，
// 且命令声明的权限与服务端实际要求一致；新增放行路由时必须同步补齐 CLI。
func TestEveryTokenRouteHasCLICoverage(t *testing.T) {
	// document、documentErr 是 Skill 命令参考内容与读取错误。
	document, documentErr := os.ReadFile("../../skills/ydxianyu-operator/references/commands.md")
	// specification、specificationErr 是 OpenAPI 契约内容与读取错误。
	specification, specificationErr := os.ReadFile("../../api/openapi.yaml")
	if documentErr != nil || specificationErr != nil {
		t.Fatal(documentErr, specificationErr)
	}
	// covered 记录已有专用命令或兜底表说明的“方法 路径”。
	covered := map[string]bool{}
	// route 是一条专用命令映射。
	for _, route := range ydcli.CommandRoutes() {
		covered[route.Method+" "+pathParameter.ReplaceAllString(route.Path, "{}")] = true
		if route.Scope == "任意" {
			continue
		}
		// scope、allowed 是服务端对该命令接口的权限判定。
		scope, allowed := requiredAPIKeyScope(route.Method, pathParameter.ReplaceAllString(route.Path, "1"))
		if !allowed || scope != route.Scope {
			t.Errorf("命令 %s 声明 %q，服务端实际 %q(%v)", route.Name, route.Scope, scope, allowed)
		}
	}
	// row 是 Skill 接口表中的一行。
	for _, row := range skillAPIRow.FindAllStringSubmatch(string(document), -1) {
		covered[row[1]+" "+pathParameter.ReplaceAllString(row[2], "{}")] = true
	}
	// contract、contractErr 是解析后的契约，用于核对令牌接口声明了 Bearer 认证。
	contract, contractErr := openapi3.NewLoader().LoadFromData(specification)
	if contractErr != nil {
		t.Fatal(contractErr)
	}
	// path、item 是契约路径及其操作集合。
	for path, item := range contract.Paths.Map() {
		// method、operation 是当前操作。
		for method, operation := range item.Operations() {
			// allowed 表示访问令牌可以调用该操作。
			if _, allowed := requiredAPIKeyScope(method, pathParameter.ReplaceAllString(path, "1")); !allowed || operation.Security == nil {
				continue
			}
			// declared 表示契约安全声明包含 bearerAuth。
			declared := false
			// requirement 是一组可选认证方式。
			for _, requirement := range *operation.Security {
				// present 表示该组包含 Bearer 认证。
				if _, present := requirement["bearerAuth"]; present {
					declared = true
				}
			}
			if !declared {
				t.Errorf("令牌可调用但契约未声明 bearerAuth: %s %s", method, path)
			}
		}
	}
	// current 是正在解析的契约路径。
	current := ""
	// line 是契约的一行文本。
	for _, line := range strings.Split(string(specification), "\n") {
		if strings.HasPrefix(line, `  "/`) || strings.HasPrefix(line, "  /") {
			current = strings.Trim(line, ` ":`)
			continue
		}
		if !strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "     ") {
			continue
		}
		// method 是当前操作的 HTTP 方法。
		method := strings.ToUpper(strings.Trim(line, " :"))
		// allowed 表示访问令牌可以调用该操作。
		if _, allowed := requiredAPIKeyScope(method, pathParameter.ReplaceAllString(current, "1")); allowed && !covered[method+" "+pathParameter.ReplaceAllString(current, "{}")] {
			t.Errorf("令牌可调用但 CLI 与 Skill 均未覆盖: %s %s", method, current)
		}
	}
}
