package outputlog

import "testing"

func TestResponseTailUnicode(t *testing.T) {
	var tail TextTail
	tail.Append("a🙂星", 4, 4)
	tail.Append("b", 4, 4)
	if tail.String() != "🙂星b" || tail.Len() != 4 {
		t.Fatal(tail.String(), tail.Len())
	}
	tail.Append("c", 4, 4)
	// UTF-16 cuts would leave a lone surrogate; preserve valid Unicode.
	if tail.String() != "星bc" || tail.Len() != 3 {
		t.Fatal(tail.String(), tail.Len())
	}
	tail.Append("12345678", 4, 2)
	if tail.String() != "78" || tail.Len() != 2 {
		t.Fatal(tail.String(), tail.Len())
	}
}
