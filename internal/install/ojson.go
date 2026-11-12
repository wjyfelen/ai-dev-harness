package install

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// 保序 JSON：settings.json 是用户的文件，重写时不许把键序打乱、不许改数字精度。
// 值的表示：*object / []any / json.Number / string / bool / nil。

type object struct {
	keys []string
	vals map[string]any
}

func newObject() *object { return &object{vals: map[string]any{}} }

func (o *object) get(k string) (any, bool) {
	v, ok := o.vals[k]
	return v, ok
}

func (o *object) set(k string, v any) {
	if _, ok := o.vals[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.vals[k] = v
}

func (o *object) del(k string) {
	if _, ok := o.vals[k]; !ok {
		return
	}
	delete(o.vals, k)
	for i, x := range o.keys {
		if x == k {
			o.keys = append(o.keys[:i], o.keys[i+1:]...)
			return
		}
	}
}

var errNotObject = errors.New("顶层不是 JSON 对象")

// parseObject 解析顶层必须是对象的 JSON；空白内容 = 空对象。
func parseObject(raw []byte) (*object, error) {
	if strings.TrimSpace(string(raw)) == "" {
		return newObject(), nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	v, err := decodeValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("JSON 之后还有多余内容")
	}
	o, ok := v.(*object)
	if !ok {
		return nil, errNotObject
	}
	return o, nil
}

func decodeValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	d, ok := tok.(json.Delim)
	if !ok {
		return tok, nil
	}
	if d == '{' {
		return decodeObject(dec)
	}
	if d == '[' {
		return decodeArray(dec)
	}
	return nil, errors.New("JSON 结构不合法")
}

func decodeObject(dec *json.Decoder) (any, error) {
	o := newObject()
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, err
		}
		k, ok := kt.(string)
		if !ok {
			return nil, errors.New("对象键不是字符串")
		}
		v, err := decodeValue(dec)
		if err != nil {
			return nil, err
		}
		o.set(k, v)
	}
	_, err := dec.Token() // '}'
	return o, err
}

func decodeArray(dec *json.Decoder) (any, error) {
	arr := []any{}
	for dec.More() {
		v, err := decodeValue(dec)
		if err != nil {
			return nil, err
		}
		arr = append(arr, v)
	}
	_, err := dec.Token() // ']'
	return arr, err
}

// marshal 以两空格缩进输出，末尾带换行。
func marshal(v any) []byte {
	var b bytes.Buffer
	writeValue(&b, v, "")
	b.WriteByte('\n')
	return b.Bytes()
}

func writeValue(b *bytes.Buffer, v any, ind string) {
	switch x := v.(type) {
	case *object:
		writeObject(b, x, ind)
	case []any:
		writeArray(b, x, ind)
	default:
		b.Write(scalar(x))
	}
}

func writeObject(b *bytes.Buffer, o *object, ind string) {
	if len(o.keys) == 0 {
		b.WriteString("{}")
		return
	}
	b.WriteString("{\n")
	for i, k := range o.keys {
		b.WriteString(ind + "  ")
		b.Write(scalar(k))
		b.WriteString(": ")
		writeValue(b, o.vals[k], ind+"  ")
		if i < len(o.keys)-1 {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	b.WriteString(ind + "}")
}

func writeArray(b *bytes.Buffer, a []any, ind string) {
	if len(a) == 0 {
		b.WriteString("[]")
		return
	}
	b.WriteString("[\n")
	for i, v := range a {
		b.WriteString(ind + "  ")
		writeValue(b, v, ind+"  ")
		if i < len(a)-1 {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	b.WriteString(ind + "]")
}

// scalar 编码标量；不转义 < > &（免得把用户命令里的 `2>/dev/null` 改写成 \u003e）。
func scalar(v any) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return bytes.TrimRight(b.Bytes(), "\n")
}
