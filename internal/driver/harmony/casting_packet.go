package harmony

import (
	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/video"
)

// packetsFromAnnexB splits one HOScrcpy Annex-B access unit into driver
// packets: a configuration packet when SPS/PPS are present, then the
// picture (IDR marked as KeyFrame).
func packetsFromAnnexB(au []byte) []driver.Packet {
	if len(au) == 0 {
		return nil
	}
	var cfg, pic [][]byte
	key := false
	for _, u := range video.SplitNALs(au) {
		if len(u) == 0 {
			continue
		}
		t := video.NALType(driver.H264, u)
		switch t {
		case 7, 8: // SPS, PPS
			cfg = append(cfg, u)
		case 9: // AUD
			// drop
		case 5: // IDR
			key = true
			pic = append(pic, u)
		default:
			if t == 1 || t == 2 || t == 3 || t == 4 {
				pic = append(pic, u)
			} else {
				// SEI and other non-VCL: keep with the picture when we have one,
				// else with config so the decoder still sees them.
				if len(pic) > 0 || len(cfg) == 0 {
					pic = append(pic, u)
				} else {
					cfg = append(cfg, u)
				}
			}
		}
	}
	var out []driver.Packet
	if len(cfg) > 0 {
		out = append(out, driver.Packet{Data: joinAnnexB(cfg), Config: true})
	}
	if len(pic) > 0 {
		out = append(out, driver.Packet{Data: joinAnnexB(pic), KeyFrame: key})
	}
	// Fallback: unclassified blob still has start codes; treat as one picture.
	if len(out) == 0 {
		out = append(out, driver.Packet{Data: append([]byte(nil), au...), KeyFrame: annexBHasIDR(au)})
	}
	return out
}

func joinAnnexB(nals [][]byte) []byte {
	n := 0
	for _, u := range nals {
		n += 4 + len(u)
	}
	out := make([]byte, 0, n)
	for _, u := range nals {
		out = append(out, 0, 0, 0, 1)
		out = append(out, u...)
	}
	return out
}

func annexBHasIDR(au []byte) bool {
	for _, u := range video.SplitNALs(au) {
		if video.NALType(driver.H264, u) == 5 {
			return true
		}
	}
	return false
}

// annexBHasConfig reports SPS or PPS in the unit.
func annexBHasConfig(au []byte) bool {
	for _, u := range video.SplitNALs(au) {
		t := video.NALType(driver.H264, u)
		if t == 7 || t == 8 {
			return true
		}
	}
	return false
}
