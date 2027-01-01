package api

import "testing"

func TestNamesMayUseAnyScript(t *testing.T) {
	for _, name := range []string{
		"Avery", "Þóra 100%", "Sunn O)))", "!!!", "†††", "مُحَمَّد", "می\u200cخواهم", "שָׁלוֹם", "\u200fשלום\u200f",
		"हिन्दी", "ไทย", "ශ්\u200dරී", "日本語", "👨\u200d👩\u200d👧", "🏴\U000E0067\U000E0062\U000E0065\U000E006E\U000E0067\U000E007F", "❤\ufe0f", "1\ufe0f\u20e3", "👍🏽",
	} {
		if got, err := Name("name", name, 100); err != nil || got != name {
			t.Errorf("%q became %q, %v", name, got, err)
		}
	}
}

func TestNamesMustBeVisibleAndOnOneLine(t *testing.T) {
	for _, name := range []string{
		"", " ", "\u200b", "\u2060\ufeff", "\u2800", "\u3164", "\uffa0", "\u115f\u1160", "\u034f", "\u0301\u0301",
		"a\nb", "a\rb", "a\tb", "a\x1b[31m", "a\u0085b", "a\u2028b", "a\u2029b", "\u202eabc", "a\u2066b\u2069", "a\x00b",
	} {
		if got, err := Name("name", name, 100); err == nil {
			t.Errorf("%q was accepted as %q", name, got)
		}
	}
}
