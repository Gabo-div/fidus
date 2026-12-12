package secretbox

import (
	"bytes"
	"testing"
)

func key(b byte) []byte { return bytes.Repeat([]byte{b}, KeySize) }

func TestRoundTrip(t *testing.T) {
	box, err := New(key(1))
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := box.Seal([]byte("secret"), "owner:totp")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("secret")) {
		t.Fatal("ciphertext contains the plaintext")
	}
	got, err := box.Open(sealed, "owner:totp")
	if err != nil || string(got) != "secret" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestSealIsRandomized(t *testing.T) {
	box, _ := New(key(1))
	a, _ := box.Seal([]byte("x"), "")
	b, _ := box.Seal([]byte("x"), "")
	if bytes.Equal(a, b) {
		t.Fatal("two seals of the same plaintext are equal")
	}
}

func TestOpenRejectsTamperingWrongKeyAndWrongContext(t *testing.T) {
	box, _ := New(key(1))
	sealed, _ := box.Seal([]byte("secret"), "a")

	tampered := bytes.Clone(sealed)
	tampered[len(tampered)-1] ^= 1
	if _, err := box.Open(tampered, "a"); err == nil {
		t.Error("tampered ciphertext opened")
	}
	other, _ := New(key(2))
	if _, err := other.Open(sealed, "a"); err == nil {
		t.Error("opened with the wrong key")
	}
	if _, err := box.Open(sealed, "b"); err == nil {
		t.Error("opened with the wrong context")
	}
	if _, err := box.Open([]byte{1, 2}, "a"); err == nil {
		t.Error("opened a truncated value")
	}
}

func TestNewRejectsShortKey(t *testing.T) {
	if _, err := New(make([]byte, 16)); err == nil {
		t.Fatal("accepted a 16-byte key")
	}
}
