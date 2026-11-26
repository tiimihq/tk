package backup_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
)

// backupHash computes the checksum itself. It must not read it back from the package under
// test, or "the manifest matches the file" would be true by construction.
func backupHash(path string) (string, int64, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", 0, err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), int64(len(raw)), nil
}
