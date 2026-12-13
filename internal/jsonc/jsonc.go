// Package jsonc 提供 JSON 的宽容解析：允许 // 注释、/* */ 块注释、
// # 注释以及对象/数组末尾的多余逗号。
//
// 标准库 encoding/json 不接受这些写法，而配置文件里写注释是刚需，
// 所以这里先做一次纯文本清洗，再交给 encoding/json。
package jsonc

import "bytes"

// Strip 去掉注释和尾逗号，返回等价的严格 JSON。
//
// 字符串字面量内部的 // 、# 不会被误删。
func Strip(src []byte) []byte {
	// 去掉 UTF-8 BOM（Windows 记事本保存会加）
	src = bytes.TrimPrefix(src, []byte{0xEF, 0xBB, 0xBF})

	out := make([]byte, 0, len(src))
	inStr := false
	escaped := false

	for i := 0; i < len(src); i++ {
		c := src[i]

		if inStr {
			out = append(out, c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}

		switch {
		case c == '"':
			inStr = true
			out = append(out, c)

		case c == '/' && i+1 < len(src) && src[i+1] == '/':
			for i < len(src) && src[i] != '\n' {
				i++
			}
			if i < len(src) {
				out = append(out, '\n')
			}

		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			i += 2
			for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
				i++
			}
			i++ // 跳过结尾的 '/'

		case c == '#':
			for i < len(src) && src[i] != '\n' {
				i++
			}
			if i < len(src) {
				out = append(out, '\n')
			}

		default:
			out = append(out, c)
		}
	}
	return dropTrailingCommas(out)
}

// dropTrailingCommas 删除 } 或 ] 前的多余逗号。
func dropTrailingCommas(src []byte) []byte {
	out := make([]byte, 0, len(src))
	inStr := false
	escaped := false

	for i := 0; i < len(src); i++ {
		c := src[i]

		if inStr {
			out = append(out, c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if c == '"' {
			inStr = true
			out = append(out, c)
			continue
		}

		if c == ',' {
			j := i + 1
			for j < len(src) && isSpace(src[j]) {
				j++
			}
			if j < len(src) && (src[j] == '}' || src[j] == ']') {
				continue // 丢弃这个逗号
			}
		}
		out = append(out, c)
	}
	return out
}

func isSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}
