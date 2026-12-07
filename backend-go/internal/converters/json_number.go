package converters

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"

	"github.com/tidwall/gjson"
)

// UnmarshalJSONPreserveNumbers 解码 JSON 并把接口字段中的数字保留为 json.Number。
// 用于需要重新序列化的跨协议改写路径，避免大整数先转成 float64 后丢失精度。
func UnmarshalJSONPreserveNumbers(data []byte, value interface{}) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	// Decode 只读取一个 JSON 值；与 json.Unmarshal 一样拒绝尾随的其他值或非法字符。
	if _, err := decoder.Token(); err != io.EOF {
		if err == nil {
			return errors.New("invalid character after top-level value")
		}
		return err
	}
	return nil
}

// gjsonValue 把 gjson.Result 转成可重新序列化的值，并保留数字字面量。
// gjson.Result.Value 会把数字直接转成 float64，不适合跨协议 JSON 改写。
func gjsonValue(result gjson.Result) interface{} {
	if result.Raw == "" {
		return result.Value()
	}
	var value interface{}
	if err := UnmarshalJSONPreserveNumbers([]byte(result.Raw), &value); err != nil {
		return result.Value()
	}
	return value
}

// JSONInt 从 JSON 解码值或内部构造值中读取整数。
// json.Number 的整数字面量直接按 int64 读取；小数和指数形式沿用 float64 截断语义。
func JSONInt(value interface{}) (int, bool) {
	switch number := value.(type) {
	case json.Number:
		if integer, err := number.Int64(); err == nil {
			return int(integer), true
		}
		floating, err := number.Float64()
		if err != nil {
			return 0, false
		}
		return int(floating), true
	case float64:
		return int(number), true
	case float32:
		return int(number), true
	case int:
		return number, true
	case int64:
		return int(number), true
	case int32:
		return int(number), true
	default:
		return 0, false
	}
}

// JSONFloat64 从 JSON 解码值或内部构造值中读取浮点数。
// 只有调用方确实需要 float64 时才使用；需要重新序列化的数值应继续保留 json.Number。
func JSONFloat64(value interface{}) (float64, bool) {
	switch number := value.(type) {
	case json.Number:
		floating, err := number.Float64()
		return floating, err == nil
	case float64:
		return number, true
	case float32:
		return float64(number), true
	case int:
		return float64(number), true
	case int64:
		return float64(number), true
	case int32:
		return float64(number), true
	default:
		return 0, false
	}
}
