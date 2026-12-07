// Package envfile 读取桌面端数据目录下的 .env，取值口径与后端进程一致。
//
// 后端进程用 godotenv.Load 加载同一个文件：解析时按行写入同一个 map，同名键后出现的
// 覆盖先出现的，因此这里同样取最后一项。Desktop 的管理凭证、进程管理器和 Agent 配置
// 都经由本包读取，避免各入口对重复键取值不一致。
package envfile

import (
	"os"
	"strings"
)

// Parse 解析 .env 内容并返回每个键最终生效的值。
//   - 同名键重复时取最后一项；
//   - 值为字面值，不做变量展开；
//   - 支持 export 前缀、`=` 或 `:` 分隔、键值两侧空格、成对单双引号
//     （双引号内 \n、\r、\"、\\ 转义），未加引号的值在“空白+#”处截去行内注释；
//   - 注释、空行与没有键名的行跳过，不使整个文件失效。
func Parse(content string) map[string]string {
	values := map[string]string{}
	for line := range strings.SplitSeq(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		key, value, ok := parseLine(line)
		if ok {
			values[key] = value
		}
	}
	return values
}

// Lookup 返回文件中该键最终生效的值及是否出现。IO 错误原样返回，由调用方决定是否回退。
func Lookup(path, key string) (string, bool, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return "", false, err
	}
	value, ok := Parse(string(content))[key]
	return value, ok, nil
}

// Read 返回文件中该键最终生效的值。文件不存在或键不存在时返回空串；其他 IO 错误原样返回。
func Read(path, key string) (string, error) {
	value, _, err := Lookup(path, key)
	if os.IsNotExist(err) {
		return "", nil
	}
	return value, err
}

func parseLine(line string) (string, string, bool) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return "", "", false
	}
	if rest, ok := strings.CutPrefix(line, "export "); ok {
		line = strings.TrimSpace(rest)
	}
	separator := strings.IndexAny(line, "=:")
	if separator < 0 {
		return "", "", false
	}
	key := strings.TrimSpace(line[:separator])
	if key == "" {
		return "", "", false
	}
	return key, parseValue(strings.TrimSpace(line[separator+1:])), true
}

func parseValue(raw string) string {
	if raw == "" {
		return ""
	}
	if quote := raw[0]; quote == '\'' || quote == '"' {
		for i := 1; i < len(raw); i++ {
			// 双引号内的转义对不结束字符串，例如 "a\"b"。
			if quote == '"' && raw[i] == '\\' && i+1 < len(raw) {
				i++
				continue
			}
			if raw[i] == quote {
				if quote == '"' {
					return unescapeDoubleQuoted(raw[1:i])
				}
				return raw[1:i]
			}
		}
		// 未闭合的引号按字面值读到行尾，单行错误不影响其他键。
		return raw[1:]
	}
	// 未加引号：与 godotenv 一致，从行尾向前找第一个“空白+#”作为行内注释起点，紧贴值的 # 不算注释。
	for i := len(raw) - 1; i > 0; i-- {
		if raw[i] == '#' && isEnvSpace(rune(raw[i-1])) {
			raw = raw[:i]
			break
		}
	}
	return strings.TrimRightFunc(raw, isEnvSpace)
}

// isEnvSpace 与 godotenv 的空白定义一致：不含换行。
func isEnvSpace(r rune) bool {
	switch r {
	case '\t', '\v', '\f', '\r', ' ', 0x85, 0xa0:
		return true
	}
	return false
}

// unescapeDoubleQuoted 与 godotenv 的双引号反转义等价：\n、\r 还原为控制字符，
// 其余 \x 去掉反斜杠（含 \" 与 \$），行尾单独的反斜杠原样保留。
func unescapeDoubleQuoted(src string) string {
	if !strings.Contains(src, `\`) {
		return src
	}
	var value strings.Builder
	value.Grow(len(src))
	for i := 0; i < len(src); i++ {
		if src[i] != '\\' || i+1 >= len(src) {
			value.WriteByte(src[i])
			continue
		}
		i++
		switch src[i] {
		case 'n':
			value.WriteByte('\n')
		case 'r':
			value.WriteByte('\r')
		default:
			value.WriteByte(src[i])
		}
	}
	return value.String()
}
