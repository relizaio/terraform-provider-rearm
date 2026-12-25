package provider

import (
	"context"
	"strings"
	"testing"
	"unicode"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// FDAW-506: the vector table of ARCH FDAW-158 r9 3.6 (GUDID string validator), row by row.

func rep(s string, n int) string { return strings.Repeat(s, n) }

const smile = "\U0001F600" // astral: 2 UTF-16 units, 4 UTF-8 bytes

func TestGudidTextValidatorVectors(t *testing.T) {
	cases := []struct {
		name   string
		value  string
		accept bool
	}{
		{"511 a", rep("a", 511), true},
		{"512 a", rep("a", 512), true},
		{"513 a", rep("a", 513), false},
		{"509 a + astral (511 units)", rep("a", 509) + smile, true},
		{"510 a + astral (512 units)", rep("a", 510) + smile, true},
		{"511 a + astral (513 units)", rep("a", 511) + smile, false},
		{"255 astral + a (511 units)", rep(smile, 255) + "a", true},
		{"256 astral (512 units, 1024 bytes)", rep(smile, 256), true},
		{"256 astral + a (513 units)", rep(smile, 256) + "a", false},
		{"300 e-acute (600 bytes)", rep("\u00E9", 300), true},
		{"512 e-acute", rep("\u00E9", 512), true},
		{"513 e-acute", rep("\u00E9", 513), false},
		{"171 U+4E2D (513 bytes)", rep("\u4E2D", 171), true},
		{"empty", "", false},
		{"space", " ", false},
		{"leading space", " Acme", false},
		{"trailing space", "Acme ", false},
		{"inner space", "Acme Corp", true},
		{"U+00A0 first", "\u00A0Acme", true},
		{"U+00A0 last", "Acme\u00A0", true},
		{"U+00A0 alone", "\u00A0", true},
		{"U+2007 first", "\u2007Acme", true},
		{"U+202F last", "Acme\u202F", true},
		{"U+3000 first", "\u3000Acme", false},
		{"U+3000 alone", "\u3000", false},
		{"U+1680 first", "\u1680Acme", false},
		{"U+2000 last", "Acme\u2000", false},
		{"U+2006 last", "Acme\u2006", false},
		{"U+2008 last", "Acme\u2008", false},
		{"U+200A last", "Acme\u200A", false},
		{"U+2028 last", "Acme\u2028", false},
		{"U+205F last", "Acme\u205F", false},
		{"U+2029 first", "\u2029Acme", false},
		{"U+2028 inside", "Ac\u2028me", true},
		{"U+200B inside", "Ac\u200Bme", false},
		{"U+200C inside", "Ac\u200Cme", false},
		{"U+FEFF inside", "Ac\uFEFFme", false},
		{"U+00AD inside", "Ac\u00ADme", false},
		{"U+180E inside", "Ac\u180Eme", false},
		{"U+FEFF first", "\uFEFFAcme", false},
		{"U+202E last", "Acme\u202E", false},
		{"U+E0041 last", "Acme\U000E0041", false},
		{"ZWJ sequence", "\U0001F468\u200D\U0001F469", false},
		{"TAB inside", "Ac\tme", false},
		{"TAB first", "\tAcme", false},
		{"LF last", "Acme\n", false},
		{"CR inside", "Ac\rme", false},
		{"U+001F last", "Acme\u001F", false},
		{"U+007F inside", "Ac\u007Fme", false},
		{"U+0085 inside", "Ac\u0085me", false},
		{"U+009F inside", "Ac\u009Fme", false},
		{"invalid UTF-8", "Ac\xFFme", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := gudidTextProblem(c.value)
			if (p == "") != c.accept {
				t.Errorf("accepted = %v (problem %q), want %v", p == "", p, c.accept)
			}
			resp := &validator.StringResponse{}
			gudidTextValidator{}.ValidateString(context.Background(), validator.StringRequest{
				Path: path.Root("medical_device").AtName("brand_name"), ConfigValue: types.StringValue(c.value)}, resp)
			if resp.Diagnostics.HasError() == c.accept {
				t.Errorf("validator error = %v, want %v: %v", resp.Diagnostics.HasError(), !c.accept, resp.Diagnostics)
			}
		})
	}
	for _, v := range []types.String{types.StringNull(), types.StringUnknown()} {
		resp := &validator.StringResponse{}
		gudidTextValidator{}.ValidateString(context.Background(), validator.StringRequest{
			Path: path.Root("medical_device").AtName("brand_name"), ConfigValue: v}, resp)
		if resp.Diagnostics.HasError() {
			t.Errorf("%v is not checked: %v", v, resp.Diagnostics)
		}
	}
}

func TestJavaWhitespaceMatchesSeparators(t *testing.T) {
	noBreak := map[rune]bool{0x00A0: true, 0x2007: true, 0x202F: true}
	for r := rune(0); r <= unicode.MaxRune; r++ {
		separator := unicode.In(r, unicode.Zs, unicode.Zl, unicode.Zp) && !noBreak[r]
		want := separator || (r >= 0x0009 && r <= 0x000D) || (r >= 0x001C && r <= 0x001F)
		if javaWhitespace(r) != want {
			t.Errorf("javaWhitespace(U+%04X) = %v, want %v", r, javaWhitespace(r), want)
		}
		if javaISOControl(r) != unicode.Is(unicode.Cc, r) {
			t.Errorf("javaISOControl(U+%04X) = %v, want unicode.Cc %v", r, javaISOControl(r), unicode.Is(unicode.Cc, r))
		}
	}
}
