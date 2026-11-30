package auth

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// skillAPIRow 匹配运营 Skill 接口表中的一行：方法、路径和权限。
var skillAPIRow = regexp.MustCompile("(?m)^\\| (GET|POST|PUT|DELETE) \\| `([^`]+)` \\| `([^`]+)` \\|$")

// pathParameter 匹配路径参数占位符。
var pathParameter = regexp.MustCompile(`\{[^}]+\}`)

// TestSkillDocumentedAPIsAreAllowed 验证 Skill 列出的接口存在于 OpenAPI，且权限与令牌映射一致。
func TestSkillDocumentedAPIsAreAllowed(t *testing.T) {
	// document、documentErr 是 Skill 命令参考。
	document, documentErr := os.ReadFile("../../agent-skills/ydxianyu-operator/references/commands.md")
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
