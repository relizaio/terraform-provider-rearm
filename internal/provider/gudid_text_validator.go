package provider

import (
	"context"
	"fmt"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
)

// maxGudidTextUnits is SupportTextBounds.MAX_GUDID_TEXT_LENGTH (FDAW-163): Java String.length(), UTF-16 code units.
const maxGudidTextUnits = 512

// javaWhitespace is Java's Character.isWhitespace(cp), the set String.strip() removes at both ends:
// U+0009-U+000D, U+001C-U+001F, and the SPACE_SEPARATOR, LINE_SEPARATOR and PARAGRAPH_SEPARATOR code points
// except the no-break spaces U+00A0, U+2007 and U+202F. Written out, not taken from Go's tables, so it cannot
// move with a Unicode version.
func javaWhitespace(r rune) bool {
	switch {
	case r >= 0x0009 && r <= 0x000D, r >= 0x001C && r <= 0x001F:
		return true
	case r == 0x0020, r == 0x1680, r >= 0x2000 && r <= 0x2006, r >= 0x2008 && r <= 0x200A,
		r == 0x2028, r == 0x2029, r == 0x205F, r == 0x3000:
		return true
	}
	return false
}

// javaISOControl is Java's Character.isISOControl(cp): U+0000-U+001F and U+007F-U+009F (TAB, LF, CR included).
func javaISOControl(r rune) bool {
	return r <= 0x001F || (r >= 0x007F && r <= 0x009F)
}

// gudidTextProblem returns why ReARM's bound (SupportTextBounds.boundedGudidDefaults -> boundedLine) would
// refuse or change s, or "" when ReARM stores s exactly as sent. boundedLine strips (Java whitespace), refuses
// over 512 UTF-16 units and any ISO control or FORMAT code point, and a blank becomes null; the plan refuses
// every value it would change, so the read after apply equals the plan.
func gudidTextProblem(s string) string {
	if !utf8.ValidString(s) {
		return "is not valid UTF-8"
	}
	if s == "" {
		return "must not be empty: leave the attribute out instead"
	}
	first, _ := utf8.DecodeRuneInString(s)
	last, _ := utf8.DecodeLastRuneInString(s)
	units := 0
	for _, r := range s {
		if javaISOControl(r) || unicode.Is(unicode.Cf, r) {
			return fmt.Sprintf("holds a control or format character (U+%04X)", r)
		}
		units += utf16.RuneLen(r)
	}
	if javaWhitespace(first) || javaWhitespace(last) {
		return "must not start or end with whitespace"
	}
	if units > maxGudidTextUnits {
		return fmt.Sprintf("is %d UTF-16 code units long; at most %d", units, maxGudidTextUnits)
	}
	return ""
}

// gudidTextValidator refuses at plan a brand_name, company_name or gmdn_code that ReARM would refuse or change.
type gudidTextValidator struct{}

var _ validator.String = gudidTextValidator{}

func (gudidTextValidator) Description(context.Context) string {
	return fmt.Sprintf("1 to %d characters (UTF-16 code units), no leading or trailing whitespace, no control or format character", maxGudidTextUnits)
}

func (v gudidTextValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (gudidTextValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if p := gudidTextProblem(req.ConfigValue.ValueString()); p != "" {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid GUDID text", req.Path.String()+" "+p)
	}
}
