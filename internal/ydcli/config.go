package ydcli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	// DefaultURL 是未显式配置时访问的本机服务地址。
	DefaultURL = "http://127.0.0.1:59188"
	// EnvURL 是覆盖服务地址的环境变量名。
	EnvURL = "YDXIANYU_URL"
	// EnvToken 是覆盖访问令牌的环境变量名；值为敏感明文。
	EnvToken = "YDXIANYU_TOKEN" //nolint:gosec // 这里只是环境变量名称，不是凭据。
	// EnvConfig 是覆盖配置文件路径的环境变量名。
	EnvConfig = "YDXIANYU_CONFIG"
	// EnvEventSecret 是事件验签密钥的环境变量名，避免密钥出现在进程参数中。
	EnvEventSecret = "YDXIANYU_EVENT_SECRET" //nolint:gosec // 这里只是环境变量名称，不是凭据。
)

// Config 是命令行保存的连接配置；Token 是明文访问令牌，只允许写入 0600 配置文件。
type Config struct {
	// URL 是服务根地址。
	URL string `json:"url"`
	// Token 是 API 访问令牌明文，禁止打印。
	Token string `json:"token"`
}

// configPath 返回配置文件路径；getenv 读取环境变量。
func configPath(getenv func(string) string) (string, error) {
	// explicit 是用户指定的配置文件路径。
	if explicit := strings.TrimSpace(getenv(EnvConfig)); explicit != "" {
		return explicit, nil
	}
	if runtime.GOOS == "windows" {
		// directory、err 保存 Windows 用户配置目录及查询错误。
		directory, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(directory, "ydxianyu-cli", "config.json"), nil
	}
	// base 是遵循 XDG 约定的配置根目录。
	base := strings.TrimSpace(getenv("XDG_CONFIG_HOME"))
	if base == "" {
		// home、err 保存当前用户主目录及查询错误。
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "ydxianyu-cli", "config.json"), nil
}

// readConfigFile 读取配置文件；文件不存在返回空配置，权限允许他人访问时拒绝读取。
func readConfigFile(path string) (Config, error) {
	// info、statErr 保存配置文件元数据及访问错误。
	info, statErr := os.Stat(path)
	if errors.Is(statErr, fs.ErrNotExist) {
		return Config{}, nil
	}
	if statErr != nil {
		return Config{}, statErr
	}
	// Windows 的权限位不反映访问控制列表，因此只在类 Unix 系统校验。
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return Config{}, fmt.Errorf("配置文件 %s 权限过宽，请执行 chmod 600 后重试", path)
	}
	// content、readErr 保存配置文件内容及读取错误。
	content, readErr := os.ReadFile(path)
	if readErr != nil {
		return Config{}, readErr
	}
	// config 是解析后的连接配置。
	var config Config
	// err 是配置 JSON 解析错误；错误信息不附带文件内容。
	if err := json.Unmarshal(content, &config); err != nil {
		return Config{}, fmt.Errorf("配置文件 %s 格式无效", path)
	}
	return config, nil
}

// loadConfig 按“环境变量优先于配置文件”合并连接配置。
func loadConfig(getenv func(string) string) (Config, error) {
	// config 是合并过程中的连接配置。
	config := Config{URL: strings.TrimSpace(getenv(EnvURL)), Token: strings.TrimSpace(getenv(EnvToken))}
	if config.URL == "" || config.Token == "" {
		// path、pathErr 保存配置文件位置及解析错误。
		path, pathErr := configPath(getenv)
		if pathErr != nil {
			return Config{}, pathErr
		}
		// stored、readErr 保存文件中的配置及读取错误。
		stored, readErr := readConfigFile(path)
		if readErr != nil {
			return Config{}, readErr
		}
		// 令牌只发给它所属的地址：用环境变量改了地址时，不套用文件里为另一地址保存的令牌。
		if config.Token == "" && (config.URL == "" || config.URL == stored.URL) {
			config.Token = stored.Token
		}
		if config.URL == "" {
			config.URL = stored.URL
		}
	}
	if config.URL == "" {
		config.URL = DefaultURL
	}
	return config, nil
}

// saveConfig 以仅所有者可读写的权限保存配置，返回实际写入路径。
func saveConfig(getenv func(string) string, config Config) (string, error) {
	// path、pathErr 保存目标配置路径及解析错误。
	path, pathErr := configPath(getenv)
	if pathErr != nil {
		return "", pathErr
	}
	// err 是创建配置目录时的错误。
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	// content、marshalErr 保存待写入的配置 JSON 及编码错误。
	content, marshalErr := json.Marshal(config)
	if marshalErr != nil {
		return "", marshalErr
	}
	// err 是写入配置文件时的错误。
	if err := os.WriteFile(path, content, 0o600); err != nil {
		return "", err
	}
	// 已存在文件不会因 WriteFile 改变权限，需要显式收紧。
	return path, os.Chmod(path, 0o600)
}
