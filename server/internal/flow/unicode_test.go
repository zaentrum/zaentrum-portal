package flow

// The portal's writer (src/lib/flow) leaves a text without quotes by the letters
// and numbers of this package's toolchain, not by the browser's: it carries them
// as a table, made by this file.

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

const unicodeTable = "../../../src/lib/flow/unicode.ts"

// The ranges of a table, each "<step from the one before>.<length less one>" in
// base 36.
func packedRanges(table *unicode.RangeTable) string {
	out := []string{}
	at, from := 0, -1
	for r := 0; r <= 0x110000; r++ {
		in := r <= 0x10ffff && unicode.Is(table, rune(r))
		if in && from < 0 {
			from = r
		}
		if !in && from >= 0 {
			p := strconv.FormatInt(int64(from-at), 36)
			if r-1 > from {
				p += "." + strconv.FormatInt(int64(r-1-from), 36)
			}
			out = append(out, p)
			at, from = r-1, -1
		}
	}
	return strings.Join(out, " ")
}

func unicodeSource() string {
	return `// Generated from the unicode tables of the Go toolchain the server is built
// with (Unicode ` + unicode.Version + `): the letters and numbers a text may hold and stay
// without quotes. A browser's own \p{L} knows newer letters, and would write
// other bytes than the server. Each range is "<step from the one before>.<length
// less one>" in base 36.
const letters = '` + packedRanges(unicode.L) + `';
const numbers = '` + packedRanges(unicode.N) + `';

function ranges(packed: string): string {
  let at = 0;
  return packed.split(' ').map((p) => {
    const [step, more = '0'] = p.split('.');
    const from = at + parseInt(step, 36);
    at = from + parseInt(more, 36);
    return ` + "`\\\\u{${from.toString(16)}}-\\\\u{${at.toString(16)}}`" + `;
  }).join('');
}

const L = ranges(letters);
/** A text that begins with a letter. */
export const LETTER = new RegExp(` + "`^[${L}]`" + `, 'u');
/** Words: a letter, then letters, numbers, spaces and the signs no reader of YAML takes for its own. */
export const PLAIN_WORDS = new RegExp(` + "`^[${L}][${L}${ranges(numbers)} _.,/()*%+=\\\\-]*$`" + `, 'u');
`
}

func TestThePortalsLettersAreThisToolchains(t *testing.T) {
	if os.Getenv("FLOW_UNICODE") == "write" {
		if err := os.WriteFile(unicodeTable, []byte(unicodeSource()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	named := regexp.MustCompile(`\(Unicode ([0-9.]+)\)`).FindSubmatch(readFile(t, unicodeTable))
	if named == nil {
		t.Fatalf("%s names no version of Unicode", unicodeTable)
	}
	if string(named[1]) != unicode.Version {
		t.Errorf("src/lib/flow/unicode.ts holds the letters of Unicode %s and this toolchain has %s. "+
			"The tests run with the toolchain of the image, GOTOOLCHAIN=go1.24.x. "+
			"Where the image's has moved, make the file anew, in server/: "+
			"GOTOOLCHAIN=go1.<image>.x FLOW_UNICODE=write go test -run Letters ./internal/flow",
			named[1], unicode.Version)
	}
}
