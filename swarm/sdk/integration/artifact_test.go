package integration_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

type todo struct {
	ID    string `json:"id"`
	State string `json:"state"`
}

// The reference fixture has sixteen build/verify/release paths and two
// parent todos. The verifier counts stored rows and hashes the exact bytes.
func countArtifact(completed int) ([]byte, string) {
	var rows []todo
	for i := range 16 {
		for _, path := range []string{"engineering/build", "engineering/verify", "product/release"} {
			rows = append(rows, todo{ID: fmt.Sprintf("%s-%02d", path, i)})
		}
	}
	rows = append(rows, todo{ID: "engineering"}, todo{ID: "product"})
	for i := range rows {
		rows[i].State = "open"
		if i < completed {
			rows[i].State = "done"
		}
	}
	b, err := json.Marshal(rows)
	if err != nil {
		panic(err)
	}
	digest := sha256.Sum256(b)
	return b, hex.EncodeToString(digest[:])
}
func verifiedCount(artifact []byte) (int, error) {
	var rows []todo
	if err := json.Unmarshal(artifact, &rows); err != nil {
		return 0, err
	}
	done := 0
	for _, r := range rows {
		if r.State == "done" {
			done++
		}
	}
	return done, nil
}
