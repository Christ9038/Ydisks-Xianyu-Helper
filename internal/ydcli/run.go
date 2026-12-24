// Package ydcli 实现 ydxianyu-cli：面向 AI Agent 与运维脚本的管理 API 命令行客户端。
//
// 本包只通过 HTTP 访问服务端，权限完全由服务端按访问令牌 scope 裁决。
// 约束：每条命令最多发出一次请求，不自动翻页、不扇出、不重试；
// 访问令牌不写入任何输出。
package ydcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"xianyu-go/internal/agentevent"
	"xianyu-go/internal/application/apikey"
)

const (
	// ExitOK 表示命令成功。
	ExitOK = 0
	// ExitFailure 表示请求失败或被服务端拒绝。
	ExitFailure = 1
	// ExitUsage 表示命令行参数错误，未发出请求。
	ExitUsage = 2
	// ExitConfirm 表示危险操作缺少 --yes，只输出了预演内容。
	ExitConfirm = 3
	// ExitStop 表示遇到风控或会话失效，调用方必须停止本批次并通知人工。
	ExitStop = 4
)

// Environment 是命令执行依赖的进程环境，测试时可整体替换。
type Environment struct {
	// Stdin 是请求体与令牌的输入流。
	Stdin io.Reader
	// Stdout 接收结果 JSON。
	Stdout io.Writer
	// Stderr 接收错误与提示。
	Stderr io.Writer
	// Getenv 读取环境变量。
	Getenv func(string) string
	// Version 是构建时注入的 CLI 版本号，空值按开发构建处理。
	Version string
	// ReadSecret 在标准输入是交互终端时不回显地读取一行敏感输入；非终端时为 nil。
	ReadSecret func(ctx context.Context) ([]byte, error)
}

// invocation 是解析后的命令行输入。
type invocation struct {
	// words 是命令词与位置参数。
	words []string
	// flags 保存带值参数，同名参数按出现顺序累积。
	flags map[string][]string
	// yes 表示调用方确认执行危险操作。
	yes bool
	// help 表示请求帮助。
	help bool
}

// value 返回参数 name 最后一次出现的值。
func (in invocation) value(name string) string {
	// values 是该参数的全部取值。
	if values := in.flags[name]; len(values) > 0 {
		return values[len(values)-1]
	}
	return ""
}

// usageError 表示调用方参数错误。
type usageError string

// Error 返回用法错误说明。
func (e usageError) Error() string { return string(e) }

// parseArguments 解析参数：--yes、--help 为布尔开关，其余 --name 必须带值。
func parseArguments(args []string) (invocation, error) {
	// parsed 是累积中的解析结果。
	parsed := invocation{flags: map[string][]string{}}
	// index 是当前处理的参数下标。
	for index := 0; index < len(args); index++ {
		// argument 是当前参数文本。
		argument := args[index]
		switch {
		case argument == "--yes":
			parsed.yes = true
		case argument == "--help" || argument == "-h":
			parsed.help = true
		case strings.HasPrefix(argument, "--"):
			// name、value、inline 拆分 --name=value 写法。
			name, value, inline := strings.Cut(argument[2:], "=")
			if !inline {
				if index+1 >= len(args) {
					return parsed, usageError("参数 --" + name + " 缺少值")
				}
				index++
				value = args[index]
			}
			parsed.flags[name] = append(parsed.flags[name], value)
		default:
			parsed.words = append(parsed.words, argument)
		}
	}
	return parsed, nil
}

// findCommand 按最长命令词前缀匹配命令，返回剩余位置参数。
func findCommand(words []string) (command, []string, bool) {
	// matched、length 保存当前最长匹配及其词数。
	matched, length := command{}, 0
	// candidate 是当前比较的命令定义。
	for _, candidate := range commands {
		// parts 是命令定义的命令词。
		parts := strings.Fields(candidate.name)
		if len(parts) > length && len(words) >= len(parts) && slices.Equal(words[:len(parts)], parts) {
			matched, length = candidate, len(parts)
		}
	}
	return matched, words[length:], length > 0
}

// expandPath 按顺序用位置参数替换路径占位符，并转义每个值。
func expandPath(template string, positional []string) (string, error) {
	// segments 是路径模板的分段。
	segments := strings.Split(template, "/")
	// used 是已消费的位置参数个数。
	used := 0
	// index、segment 遍历模板分段。
	for index, segment := range segments {
		if !strings.HasPrefix(segment, "{") {
			continue
		}
		if used >= len(positional) {
			return "", usageError("缺少位置参数 " + segment)
		}
		// value 是当前占位符的实参；拒绝可能改变路径结构的取值。
		value := positional[used]
		if value == "" || value == "." || value == ".." {
			return "", usageError("位置参数无效: " + segment)
		}
		segments[index] = url.PathEscape(value)
		used++
	}
	if used != len(positional) {
		return "", usageError("多余的位置参数: " + strings.Join(positional[used:], " "))
	}
	return strings.Join(segments, "/"), nil
}

// readInput 读取 --file 指定的文件，- 表示标准输入。
func readInput(env Environment, path string) ([]byte, error) {
	if path == "-" {
		return io.ReadAll(env.Stdin)
	}
	return os.ReadFile(path)
}

// jsonBody 读取并校验 JSON 请求体文件。
func jsonBody(env Environment, path string) ([]byte, error) {
	// content、err 保存请求体内容及读取错误。
	content, err := readInput(env, path)
	if err != nil {
		return nil, usageError("读取请求体失败: " + err.Error())
	}
	if !json.Valid(content) {
		return nil, usageError("请求体不是合法 JSON")
	}
	return content, nil
}

// fieldsBody 按字段定义从命令参数拼装 JSON 请求体。
func fieldsBody(in invocation, fields []bodyField) ([]byte, error) {
	// payload 是待编码的请求字段。
	payload := map[string]any{}
	// field 是当前字段定义。
	for _, field := range fields {
		// raw 是命令行提供的原始值。
		raw := in.value(field.flag)
		if raw == "" {
			// provided 表示调用方显式写了该参数。
			if _, provided := in.flags[field.flag]; provided && field.allowEmpty {
				payload[field.name] = ""
				continue
			}
			if field.required {
				return nil, usageError("缺少参数 --" + field.flag)
			}
			continue
		}
		if field.boolean {
			if raw != "true" && raw != "false" {
				return nil, usageError("参数 --" + field.flag + " 必须是 true 或 false")
			}
			payload[field.name] = raw == "true"
			continue
		}
		if !field.number {
			payload[field.name] = raw
			continue
		}
		// number、err 保存整数字段解析结果。
		number, err := strconv.Atoi(raw)
		if err != nil {
			return nil, usageError("参数 --" + field.flag + " 必须是整数")
		}
		payload[field.name] = number
	}
	if len(payload) == 0 {
		return nil, usageError("至少提供一个字段参数")
	}
	return json.Marshal(payload)
}

// multipartBody 将 --field k=v 与 --attach k=path 编码为 multipart 表单。
func multipartBody(in invocation) ([]byte, string, error) {
	// buffer、writer 保存编码中的表单。
	var buffer bytes.Buffer
	// writer 是写入 buffer 的 multipart 编码器。
	writer := multipart.NewWriter(&buffer)
	// pair 是一个普通表单字段。
	for _, pair := range in.flags["field"] {
		// name、value、ok 拆分字段名与值。
		name, value, ok := strings.Cut(pair, "=")
		if !ok || name == "" {
			return nil, "", usageError("--field 应写作 名称=值")
		}
		// err 是写入表单字段的错误。
		if err := writer.WriteField(name, value); err != nil {
			return nil, "", err
		}
	}
	// pair 是一个文件字段。
	for _, pair := range in.flags["attach"] {
		// name、path、ok 拆分字段名与本地文件路径。
		name, path, ok := strings.Cut(pair, "=")
		if !ok || name == "" || path == "" {
			return nil, "", usageError("--attach 应写作 名称=文件路径")
		}
		// content、err 保存附件内容及读取错误。
		content, err := os.ReadFile(path)
		if err != nil {
			return nil, "", usageError("读取附件失败: " + err.Error())
		}
		// part、err 保存附件表单分段写入器；服务端按分段内容类型校验图片，必须如实声明。
		part, err := writer.CreatePart(attachmentHeader(name, filepath.Base(path), content))
		if err != nil {
			return nil, "", err
		}
		// err 是写入附件内容的错误。
		if _, err := part.Write(content); err != nil {
			return nil, "", err
		}
	}
	if len(in.flags["field"])+len(in.flags["attach"]) == 0 {
		return nil, "", usageError("需要至少一个 --field 或 --attach")
	}
	// err 是写入表单结束边界的错误。
	if err := writer.Close(); err != nil {
		return nil, "", err
	}
	return buffer.Bytes(), writer.FormDataContentType(), nil
}

// headerEscaper 按标准库 multipart 的规则转义引号字符串，并去掉可能注入头部的换行。
var headerEscaper = strings.NewReplacer("\\", "\\\\", `"`, "\\\"", "\r", "", "\n", "")

// attachmentHeader 构造文件分段头；内容类型先按扩展名判定，无法判定时嗅探内容。
func attachmentHeader(field, filename string, content []byte) textproto.MIMEHeader {
	// contentType 是附件的媒体类型。
	contentType := mime.TypeByExtension(strings.ToLower(filepath.Ext(filename)))
	if contentType == "" {
		contentType = http.DetectContentType(content)
	}
	return textproto.MIMEHeader{
		"Content-Disposition": {`form-data; name="` + headerEscaper.Replace(field) + `"; filename="` + headerEscaper.Replace(filename) + `"`},
		"Content-Type":        {contentType},
	}
}

// rejectUnknownFlags 在 in 含有 allowed 之外的参数时返回用法错误；name 是命令名称。静默忽略会让调用方误以为筛选或地址已生效。
func rejectUnknownFlags(in invocation, name string, allowed ...string) error {
	// flag 是调用方提供的参数名。
	for flag := range in.flags {
		if !slices.Contains(allowed, flag) {
			return usageError("命令 " + name + " 不支持参数 --" + flag)
		}
	}
	return nil
}

// allowedFlags 返回命令接受的参数名，用于拒绝拼写错误而不是静默忽略。
func allowedFlags(selected command) []string {
	// names 是允许的参数名集合。
	names := append([]string{"format", "url"}, selected.query...)
	switch selected.body {
	case bodyFile, bodyOptionalFile:
		names = append(names, "file")
	case bodyMultipart:
		names = append(names, "field", "attach")
	case bodyFields:
		// field 是当前字段定义。
		for _, field := range selected.fields {
			names = append(names, field.flag)
		}
	case bodyNone:
	}
	return names
}

// buildRequest 根据命令定义与输入构造唯一一次请求。
func buildRequest(env Environment, in invocation, selected command, positional []string) (request, error) {
	// flagErr 表示调用方使用了命令不支持的参数。
	if flagErr := rejectUnknownFlags(in, selected.name, allowedFlags(selected)...); flagErr != nil {
		return request{}, flagErr
	}
	// path、err 保存展开后的请求路径。
	path, err := expandPath(selected.path, positional)
	if err != nil {
		return request{}, err
	}
	// result 是构造中的请求。
	result := request{method: selected.method, path: path, query: url.Values{}}
	// name 是命令支持的查询参数。
	for _, name := range selected.query {
		// value 是调用方提供的查询值。
		if value := in.value(name); value != "" {
			result.query.Set(name, value)
		}
	}
	switch selected.body {
	case bodyFile, bodyOptionalFile:
		// file 是请求体文件路径。
		file := in.value("file")
		if file == "" {
			if selected.body == bodyFile {
				return request{}, usageError("缺少参数 --file（- 表示标准输入）")
			}
			result.body = []byte("{}")
		} else if result.body, err = jsonBody(env, file); err != nil {
			return request{}, err
		}
		result.contentType = "application/json"
	case bodyFields:
		if result.body, err = fieldsBody(in, selected.fields); err != nil {
			return request{}, err
		}
		result.contentType = "application/json"
	case bodyMultipart:
		if result.body, result.contentType, err = multipartBody(in); err != nil {
			return request{}, err
		}
	case bodyNone:
	}
	return result, nil
}

// rawCommand 构造 api <METHOD> <path> 兜底命令的请求；只允许管理 API 与健康检查路径。
func rawCommand(env Environment, in invocation) (request, bool, error) {
	if len(in.words) != 3 {
		return request{}, false, usageError("用法: api <METHOD> <path> [--file body.json]")
	}
	if err := rejectUnknownFlags(in, "api", "format", "url", "file"); err != nil { // err 表示使用了不支持的参数。
		return request{}, false, err
	}
	// method 是大写后的 HTTP 方法。
	method := strings.ToUpper(in.words[1])
	if !slices.Contains([]string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}, method) {
		return request{}, false, usageError("不支持的 HTTP 方法")
	}
	// target、err 保存解析出的相对路径与查询串。
	target, err := url.Parse(in.words[2])
	if err != nil || target.Host != "" || target.Scheme != "" || strings.Contains(target.Path, "..") ||
		(target.Path != "/health" && !strings.HasPrefix(target.Path, "/api/v1/")) {
		return request{}, false, usageError("path 必须是 /health 或以 /api/v1/ 开头的相对路径")
	}
	// result 是构造中的请求。
	result := request{method: method, path: target.EscapedPath(), query: target.Query()}
	// file 是可选请求体文件。
	if file := in.value("file"); file != "" {
		if result.body, err = jsonBody(env, file); err != nil {
			return request{}, false, err
		}
		result.contentType = "application/json"
	}
	return result, method != http.MethodGet, nil
}

// Run 执行一条命令并返回退出码。ctx 取消会中止正在进行的请求和标准输入读取。
func Run(ctx context.Context, args []string, env Environment) int {
	env.Stdin = cancellableReader{ctx: ctx, source: env.Stdin}
	// in、err 保存解析后的命令输入。
	in, err := parseArguments(args)
	if err != nil {
		return fail(env, err)
	}
	if len(in.words) == 0 || in.words[0] == "help" || in.help {
		printHelp(env.Stdout)
		return ExitOK
	}
	switch {
	case len(in.words) == 1 && in.words[0] == "version":
		return printVersion(env)
	case len(in.words) == 2 && in.words[0] == "auth" && in.words[1] == "login":
		if err := rejectUnknownFlags(in, "auth login", "url", "format"); err != nil { // err 表示使用了不支持的参数。
			return fail(env, err)
		}
		return login(ctx, env, in)
	case len(in.words) == 2 && in.words[0] == "events" && in.words[1] == "verify":
		if err := rejectUnknownFlags(in, "events verify", "secret-file", "timestamp", "signature", "format"); err != nil { // err 表示使用了不支持的参数。
			return fail(env, err)
		}
		return verifyEvent(env, in, time.Now())
	}
	// outgoing、dangerous 保存待发送请求及其是否需要确认。
	var (
		outgoing  request
		dangerous bool
	)
	if in.words[0] == "api" {
		outgoing, dangerous, err = rawCommand(env, in)
	} else {
		// selected、positional、found 保存匹配到的命令与剩余参数。
		selected, positional, found := findCommand(in.words)
		if !found {
			return fail(env, usageError("未知命令: "+strings.Join(in.words, " ")+"（运行 ydxianyu-cli help 查看）"))
		}
		dangerous = selected.dangerous
		outgoing, err = buildRequest(env, in, selected, positional)
	}
	if err != nil {
		return fail(env, err)
	}
	// config、err 保存连接配置。
	config, err := loadConfig(env.Getenv)
	if err != nil {
		return fail(env, err)
	}
	// override 是 --url 指定的地址；改地址时只接受环境变量令牌，避免把已存令牌发往别处。
	if override := in.value("url"); override != "" && override != config.URL {
		config = Config{URL: override, Token: strings.TrimSpace(env.Getenv(EnvToken))}
	}
	if dangerous && !in.yes {
		return preview(env, outgoing)
	}
	if config.Token == "" {
		return fail(env, usageError("未配置访问令牌：设置 "+EnvToken+" 或运行 auth login"))
	}
	// body、err 保存响应内容。
	body, err := send(ctx, newHTTPClient(), config, outgoing)
	if err != nil {
		return fail(env, err)
	}
	return render(env, body, in.value("format"))
}

// printVersion 输出本地 CLI 版本，不读取配置也不访问服务端。
func printVersion(env Environment) int {
	// version 是构建版本；未注入时标记为开发构建。
	version := env.Version
	if version == "" {
		version = "dev"
	}
	writeJSON(env.Stdout, map[string]string{"version": version})
	return ExitOK
}

// preview 输出危险操作的预演内容，不发送请求。
func preview(env Environment, outgoing request) int {
	// summary 是预演描述。
	summary := map[string]any{"dry_run": true, "method": outgoing.method, "path": outgoing.path, "query": outgoing.query.Encode()}
	if outgoing.contentType == "application/json" {
		summary["body"] = json.RawMessage(outgoing.body)
	} else if len(outgoing.body) > 0 {
		summary["body_bytes"] = len(outgoing.body)
	}
	writeJSON(env.Stdout, summary)
	_, _ = fmt.Fprintln(env.Stderr, "未发送请求：这是会产生实际影响的操作，确认后追加 --yes 执行。")
	return ExitConfirm
}

// login 将地址与访问令牌写入配置文件；ctx 取消会放弃等待输入且不写文件。
// 令牌来自交互终端的隐藏输入或标准输入，不接受命令行参数，避免进入进程列表和历史。
func login(ctx context.Context, env Environment, in invocation) int {
	// config 是待保存的连接配置，令牌在读取后填入。
	config := Config{URL: firstNonEmpty(in.value("url"), env.Getenv(EnvURL), DefaultURL)}
	// err 是地址格式校验错误；在要求输入令牌之前报告。
	if _, err := resolveURL(config.URL, "", nil); err != nil {
		return fail(env, usageError(err.Error()))
	}
	// content、err 保存输入的令牌及读取错误。
	content, err := readToken(ctx, env, config.URL)
	if err != nil {
		return fail(env, err)
	}
	config.Token = strings.TrimSpace(string(content))
	if !strings.HasPrefix(config.Token, apikey.TokenPrefix) {
		return fail(env, usageError("没有读到有效的访问令牌（应以 "+apikey.TokenPrefix+" 开头）"))
	}
	// path、err 保存写入位置及错误。
	path, err := saveConfig(env.Getenv, config)
	if err != nil {
		return fail(env, err)
	}
	writeJSON(env.Stdout, map[string]any{"saved": path, "url": config.URL})
	return ExitOK
}

// readToken 读取访问令牌：交互终端下向标准错误输出提示并隐藏输入，否则读取标准输入到结束。
func readToken(ctx context.Context, env Environment, address string) ([]byte, error) {
	if env.ReadSecret == nil {
		return io.ReadAll(io.LimitReader(env.Stdin, 4096))
	}
	_, _ = fmt.Fprintf(env.Stderr, "服务地址: %s（可用 --url 修改）\n请粘贴访问令牌后回车（输入不显示，Ctrl+C 取消）: ", address)
	// content、err 保存隐藏输入的内容及读取错误。
	content, err := env.ReadSecret(ctx)
	// 回车不回显，补一个换行让后续输出另起一行。
	_, _ = fmt.Fprintln(env.Stderr)
	return content, err
}

// verifyEvent 校验从标准输入读取的事件报文签名；密钥来自环境变量或 --secret-file。
func verifyEvent(env Environment, in invocation, now time.Time) int {
	// secret 是渠道签名密钥明文，只存在于本次调用栈。
	secret := env.Getenv(EnvEventSecret)
	// path 是可选的密钥文件。
	if path := in.value("secret-file"); path != "" {
		// content、err 保存密钥文件内容。
		content, err := os.ReadFile(path)
		if err != nil {
			return fail(env, usageError("读取密钥文件失败: "+err.Error()))
		}
		secret = strings.TrimSpace(string(content))
	}
	if secret == "" {
		return fail(env, usageError("缺少签名密钥：设置 "+EnvEventSecret+" 或 --secret-file"))
	}
	// body、err 保存原始事件报文。
	body, err := io.ReadAll(io.LimitReader(env.Stdin, 1<<20))
	if err != nil {
		return fail(env, err)
	}
	// err 是验签失败原因。
	if err := agentevent.Verify(secret, in.value("timestamp"), in.value("signature"), body, now, agentevent.DefaultTolerance); err != nil {
		return fail(env, err)
	}
	return render(env, body, "")
}

// fail 将错误写到标准错误并返回对应退出码。
func fail(env Environment, err error) int {
	// remote 是服务端返回的结构化错误。
	var remote *apiError
	if errors.As(err, &remote) {
		writeJSON(env.Stderr, map[string]any{"error": remote})
		if remote.requiresStop() {
			_, _ = fmt.Fprintln(env.Stderr, "检测到风控或登录失效：立即停止本批次操作并通知人工，不要重试。")
			return ExitStop
		}
		return ExitFailure
	}
	// usage 区分未发出请求的参数错误。
	var usage usageError
	// code、exit 是错误码与退出码。
	code, exit := "request_failed", ExitFailure
	if errors.As(err, &usage) {
		code, exit = "usage", ExitUsage
	}
	writeJSON(env.Stderr, map[string]any{"error": map[string]string{"code": code, "message": err.Error()}})
	return exit
}

// writeJSON 以单行 JSON 写出值。
func writeJSON(w io.Writer, value any) {
	// encoder 保持中文与 URL 字符原样输出。
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(value)
}

// render 输出响应；format 为 table 且能识别出对象数组时按表格输出。
func render(env Environment, body []byte, format string) int {
	if format == "table" {
		// rows 是响应中可制表的对象数组。
		if rows := tableRows(body); rows != nil {
			printTable(env.Stdout, rows)
			return ExitOK
		}
	}
	// text 是保证以换行结尾的原始响应。
	text := bytes.TrimRight(body, "\n")
	_, _ = fmt.Fprintf(env.Stdout, "%s\n", text)
	return ExitOK
}

// tableRows 从顶层数组或 data、items、list 字段提取对象数组。
func tableRows(body []byte) []map[string]any {
	// rows 是解析出的对象数组。
	var rows []map[string]any
	if json.Unmarshal(body, &rows) == nil {
		return rows
	}
	// envelope 是带包装的响应对象。
	var envelope map[string]json.RawMessage
	if json.Unmarshal(body, &envelope) != nil {
		return nil
	}
	// key 是常见的列表字段名。
	for _, key := range []string{"data", "items", "list"} {
		if json.Unmarshal(envelope[key], &rows) == nil && rows != nil {
			return rows
		}
	}
	return nil
}

// printTable 只输出标量列，按列名排序。
func printTable(w io.Writer, rows []map[string]any) {
	// seen 记录出现过的标量列名。
	seen := map[string]bool{}
	// row 是当前数据行。
	for _, row := range rows {
		// key、value 是当前列。
		for key, value := range row {
			switch value.(type) {
			case map[string]any, []any:
			default:
				seen[key] = true
			}
		}
	}
	// columns 是排序后的列名。
	columns := make([]string, 0, len(seen))
	// key 是当前列名。
	for key := range seen {
		columns = append(columns, key)
	}
	sort.Strings(columns)
	// table 是对齐写入器。
	table := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(table, strings.Join(columns, "\t"))
	// row 是当前数据行。
	for _, row := range rows {
		// cells 是当前行的单元格文本。
		cells := make([]string, len(columns))
		// index、column 遍历列。
		for index, column := range columns {
			if row[column] != nil {
				cells[index] = strings.NewReplacer("\t", " ", "\n", " ").Replace(fmt.Sprint(row[column]))
			}
		}
		_, _ = fmt.Fprintln(table, strings.Join(cells, "\t"))
	}
	_ = table.Flush()
}

// printHelp 输出命令清单。
func printHelp(w io.Writer) {
	_, _ = fmt.Fprintf(w, `ydxianyu-cli：Ydisks 闲鱼助手管理命令行

配置: %s、%s 环境变量，或 auth login [--url 地址]（终端中按提示粘贴令牌，也可用 < 令牌文件）
全局: --format json|table  --url 地址  --yes（确认危险操作）
退出码: 0 成功，1 失败，2 用法错误，3 需要 --yes，4 风控或登录失效（必须停止）

命令（* 表示需要 --yes）:
  version                                   显示 CLI 版本（不访问服务端）
  auth login                                保存访问令牌（终端提示输入或标准输入）
  events verify --timestamp T --signature S  校验事件签名（报文走标准输入）
  api <METHOD> <path> [--file body.json]    直接调用管理 API（非 GET 需要 --yes）
`, EnvURL, EnvToken)
	// item 是当前命令定义。
	for _, item := range commands {
		// usage 是命令词加路径占位符。
		usage := item.name
		// segment 是路径模板分段。
		for _, segment := range strings.Split(item.path, "/") {
			if strings.HasPrefix(segment, "{") {
				usage += " <" + strings.Trim(segment, "{}") + ">"
			}
		}
		// name 是查询参数名。
		for _, name := range item.query {
			usage += " [--" + name + "]"
		}
		// field 是请求体字段参数。
		for _, field := range item.fields {
			if field.required {
				usage += " --" + field.flag
			} else {
				usage += " [--" + field.flag + "]"
			}
		}
		switch item.body {
		case bodyFile:
			usage += " --file F"
		case bodyOptionalFile:
			usage += " [--file F]"
		case bodyNone, bodyFields, bodyMultipart:
		}
		// mark 标记危险操作。
		mark := " "
		if item.dangerous {
			mark = "*"
		}
		_, _ = fmt.Fprintf(w, "%s %s\n      %s [%s]\n", mark, usage, item.help, item.scope)
	}
}
