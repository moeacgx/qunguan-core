package captcha

import (
	"bytes"
	"testing"
)

func TestPNG(t *testing.T) {
	code, err := Code(5)
	if err != nil {
		t.Fatal(err)
	}
	if len(code) != 5 {
		t.Fatalf("code %q", code)
	}
	png, err := PNG(code)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(png, []byte("\x89PNG")) {
		t.Fatal("not png")
	}
}

func TestDecodeRoundTrip(t *testing.T) {
	for i := 0; i < 20; i++ {
		code, err := Code(5)
		if err != nil {
			t.Fatal(err)
		}
		png, err := PNG(code)
		if err != nil {
			t.Fatal(err)
		}
		got, err := Decode(png)
		if err != nil {
			t.Fatal(err)
		}
		if got != code {
			t.Fatalf("decode %q, want %q", got, code)
		}
	}
	if _, err := Decode([]byte("not a png")); err == nil {
		t.Fatal("bad png decoded")
	}
}
