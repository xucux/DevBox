package kit

import "testing"

func TestDictionariesLoad(t *testing.T) {
	i, err := NewI18n(LangZH)
	if err != nil {
		t.Fatal(err)
	}
	if got := i.T("app.name"); got != "DevBox" {
		t.Fatalf("app.name = %q", got)
	}
	if got := i.T("nav.notes"); got != "笔记" {
		t.Fatalf("nav.notes = %q", got)
	}
}

// 英文词典缺键时界面会静默退回中文，只有测试能拦住这种「看起来没坏」的漏翻。
func TestEnglishDictionaryComplete(t *testing.T) {
	i, err := NewI18n(LangEN)
	if err != nil {
		t.Fatal(err)
	}
	if missing := i.Missing(LangEN); len(missing) > 0 {
		t.Fatalf("英文词典缺少 %d 个键: %v", len(missing), missing)
	}
}

func TestFallbackAndFormat(t *testing.T) {
	i, err := NewI18n(LangEN)
	if err != nil {
		t.Fatal(err)
	}
	if got := i.T("no.such.key"); got != "no.such.key" {
		t.Fatalf("缺键应返回键本身，得到 %q", got)
	}
	got := i.Tf("shell.planned", "stage", "P3")
	if got != "Planned iteration: P3" {
		t.Fatalf("格式化结果 = %q", got)
	}
}

func TestNormalizeLangAndNext(t *testing.T) {
	if NormalizeLang("EN") != LangEN || NormalizeLang("zh") != LangZH || NormalizeLang("") != LangZH {
		t.Fatal("语言归一化不符合预期")
	}
	i, _ := NewI18n(LangZH)
	if i.Next() != LangEN {
		t.Fatalf("中文的下一个语言应为英文，得到 %q", i.Next())
	}
	i.SetLang(LangEN)
	if i.Next() != LangZH {
		t.Fatalf("英文的下一个语言应为中文，得到 %q", i.Next())
	}
}
