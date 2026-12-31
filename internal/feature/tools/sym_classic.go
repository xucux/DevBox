package tools

import (
	"strings"
	"unicode"
)

// 本文件是三种经典「密码」：异或、摩斯密码、凯撒密码。都不涉及密钥派生，纯字节/文本变换。

// xorBytes 按字节循环异或密钥；key 为空时返回 nil。
func xorBytes(data, key []byte) []byte {
	if len(key) == 0 {
		return nil
	}
	out := make([]byte, len(data))
	for i, b := range data {
		out[i] = b ^ key[i%len(key)]
	}
	return out
}

// caesarShift 把 A–Z / a–z 循环位移 shift（负数即反向）；其它字符不变。
func caesarShift(text string, shift int) string {
	shift = ((shift % 26) + 26) % 26
	if shift == 0 {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	for _, r := range text {
		switch {
		case r >= 'a' && r <= 'z':
			r = 'a' + (r-'a'+rune(shift))%26
		case r >= 'A' && r <= 'Z':
			r = 'A' + (r-'A'+rune(shift))%26
		}
		b.WriteRune(r)
	}
	return b.String()
}

// morseTable 是国际摩斯码表（大写字母、数字与常用标点）。
var morseTable = map[rune]string{
	'A': ".-", 'B': "-...", 'C': "-.-.", 'D': "-..", 'E': ".", 'F': "..-.",
	'G': "--.", 'H': "....", 'I': "..", 'J': ".---", 'K': "-.-", 'L': ".-..",
	'M': "--", 'N': "-.", 'O': "---", 'P': ".--.", 'Q': "--.-", 'R': ".-.",
	'S': "...", 'T': "-", 'U': "..-", 'V': "...-", 'W': ".--", 'X': "-..-",
	'Y': "-.--", 'Z': "--..",
	'0': "-----", '1': ".----", '2': "..---", '3': "...--", '4': "....-",
	'5': ".....", '6': "-....", '7': "--...", '8': "---..", '9': "----.",
	'.': ".-.-.-", ',': "--..--", '?': "..--..", '\'': ".----.", '!': "-.-.--",
	'/': "-..-.", '(': "-.--.", ')': "-.--.-", '&': ".-...", ':': "---...",
	';': "-.-.-.", '=': "-...-", '+': ".-.-.", '-': "-....-", '_': "..--.-",
	'"': ".-..-.", '$': "...-..-", '@': ".--.-.",
}

var morseReverse = func() map[string]rune {
	m := make(map[string]rune, len(morseTable))
	for r, code := range morseTable {
		m[code] = r
	}
	return m
}()

// morseCharError 表示输入里有摩斯码表不支持的字符；文案由界面层本地化。
type morseCharError struct{ ch rune }

func (e *morseCharError) Error() string { return "unsupported character" }

// morseTokenError 表示解码时出现无法识别的摩斯码。
type morseTokenError struct{ token string }

func (e *morseTokenError) Error() string { return "unknown morse code" }

// morseEncode 把文本编码为摩斯码：字母之间空格，单词之间 " / "。
func morseEncode(text string) (string, error) {
	words := strings.Fields(text)
	if len(words) == 0 {
		return "", nil
	}
	encoded := make([]string, 0, len(words))
	for _, word := range words {
		letters := make([]string, 0, len(word))
		for _, r := range word {
			code, ok := morseTable[unicode.ToUpper(r)]
			if !ok {
				return "", &morseCharError{ch: r}
			}
			letters = append(letters, code)
		}
		encoded = append(encoded, strings.Join(letters, " "))
	}
	return strings.Join(encoded, " / "), nil
}

// morseDecode 把摩斯码还原为文本：字母以空白分隔，单词以 "/" 或 "|" 分隔。
func morseDecode(text string) (string, error) {
	text = strings.ReplaceAll(text, "|", "/")
	words := strings.Split(text, "/")
	out := make([]string, 0, len(words))
	for _, word := range words {
		tokens := strings.Fields(word)
		if len(tokens) == 0 {
			continue
		}
		var b strings.Builder
		for _, token := range tokens {
			r, ok := morseReverse[token]
			if !ok {
				return "", &morseTokenError{token: token}
			}
			b.WriteRune(r)
		}
		out = append(out, b.String())
	}
	return strings.Join(out, " "), nil
}
