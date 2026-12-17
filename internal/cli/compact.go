package cli

import (
	"fmt"
	"io"
	"os"

	"github.com/openclaw/beam/internal/packet"
)

func compactCommand(o options, reviewed packet.Reviewed, in io.Reader, out io.Writer) (any, error) {
	dst := o.values["out"]
	if dst != "" && dst != "-" {
		target, err := os.Stat(dst)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		if target != nil {
			var source os.FileInfo
			if o.args[0] == "-" {
				if f, ok := in.(*os.File); ok {
					source, err = f.Stat()
				}
			} else {
				source, err = os.Stat(o.args[0])
			}
			if err != nil {
				return nil, err
			}
			if source != nil && os.SameFile(source, target) {
				return nil, fmt.Errorf("--out must differ from the source packet")
			}
		}
	}
	_, compacted, report, err := repack(reviewed, o.clean)
	if err != nil {
		return nil, err
	}
	transform := packet.Transform{Operation: "compact", Version: 1, InputDigest: packet.Digest(reviewed.Raw), OutputDigest: packet.Digest(compacted)}
	result := map[string]any{"sourceDigest": transform.InputDigest, "digest": transform.OutputDigest, "bytes": len(compacted), "report": report, "transform": transform}
	if dst != "" && dst != "-" {
		if err := save(dst, compacted, out); err != nil {
			return nil, err
		}
		result["path"] = dst
		return result, nil
	}
	if o.values["json"] != "" {
		return nil, writePacketReceipt(out, compacted, result)
	}
	return nil, save("-", compacted, out)
}
