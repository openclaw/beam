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
	result := map[string]any{"sourceDigest": packet.Digest(reviewed.Raw), "digest": packet.Digest(compacted), "bytes": len(compacted), "report": report}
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
