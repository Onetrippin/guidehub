package password

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
)

func TestArgon2idUsesUniqueSaltAndRequiredParameters(t *testing.T) {
	hasher := Argon2id{}
	first, err := hasher.Hash("a sufficiently long password")
	if err != nil {
		t.Fatal(err)
	}
	second, err := hasher.Hash("a sufficiently long password")
	if err != nil {
		t.Fatal(err)
	}
	parse := func(hash string) []byte {
		t.Helper()
		parts := strings.Split(hash, "$")
		if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != "v=19" {
			t.Fatalf("not a PHC Argon2id hash: %q", hash)
		}
		var memoryKiB, iterations, lanes int
		if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memoryKiB, &iterations, &lanes); err != nil {
			t.Fatal(err)
		}
		if memoryKiB < 19*1024 || iterations < 2 || lanes < 1 {
			t.Fatalf("parameters = %s, below minimum", parts[3])
		}
		salt, err := base64.RawStdEncoding.DecodeString(parts[4])
		if err != nil || len(salt) < 16 {
			t.Fatalf("invalid salt %q", parts[4])
		}
		return salt
	}
	if string(parse(first)) == string(parse(second)) {
		t.Fatal("two hashes used the same salt")
	}
}
