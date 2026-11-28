// Package envfile 读取桌面端现有配置中按首项生效的字段。
package envfile

import (
	"os"
	"strings"
)

// ReadFirst 返回文件中第一个匹配项的字面值。IO 错误交由调用方决定是否回退。
func ReadFirst(path, key string) (string, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	for line := range strings.SplitSeq(string(content), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") {
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		name = strings.TrimSpace(name)
		name, _ = strings.CutPrefix(name, "export ")
		if ok && strings.TrimSpace(name) == key {
			return strings.Trim(strings.TrimSpace(value), `"'`), nil
		}
	}
	return "", nil
}
