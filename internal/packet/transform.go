package packet

import (
	"errors"
	"regexp"
)

// Transform identifies one observed operation on a reviewed packet. The input
// digest comes from the supplied receipt; it does not authenticate the author.
type Transform struct {
	Operation    string `json:"operation"`
	Version      int    `json:"version"`
	InputDigest  string `json:"inputDigest"`
	OutputDigest string `json:"outputDigest"`
}

var digestSyntax = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

func (t Transform) Check(raw []byte) error {
	if t.Operation != "compact" || t.Version != 1 || !digestSyntax.MatchString(t.InputDigest) || t.OutputDigest != Digest(raw) {
		return errors.New("compact lineage does not match this packet and transform version")
	}
	return nil
}
