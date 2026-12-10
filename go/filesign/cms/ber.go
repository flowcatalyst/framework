package cms

import (
	"errors"
	"fmt"
)

const maxBERDepth = 64

// berToDER converts BER-encoded ASN.1 (including indefinite-length encodings emitted by
// streaming CMS signers such as SAP SSF and `openssl cms -sign -stream`) into definite-length DER.
// Already-canonical definite-length DER passes through in a single validation pass with zero copies.
func berToDER(in []byte) ([]byte, error) {
	canonical, rest, err := checkCanonicalDER(in, 0)
	if err != nil {
		return nil, err
	}
	if canonical {
		if len(rest) != 0 {
			return nil, fmt.Errorf("cms: trailing bytes after ASN.1 structure (%d bytes)", len(rest))
		}
		return in, nil
	}

	sizes := make([]int, 0)
	totalLen, rest, err := measureBER(in, 0, &sizes)
	if err != nil {
		return nil, err
	}
	if len(rest) != 0 {
		return nil, fmt.Errorf("cms: trailing bytes after ASN.1 structure (%d bytes)", len(rest))
	}
	out := make([]byte, 0, totalLen)
	sizeIdx := 0
	writeBER(in, sizes, &sizeIdx, &out)
	return out, nil
}

// parseBERHeader parses the ASN.1 tag and length prefix at the start of in.
// For indefinite length (0x80), indefinite is true and length is 0.
// canonical is true iff the length encoding is minimal definite-length DER.
func parseBERHeader(in []byte) (tagEnd int, constructed, indefinite, canonical bool, contentStart, length int, err error) {
	if len(in) < 2 {
		return 0, false, false, false, 0, 0, errors.New("cms: truncated ASN.1 element")
	}

	// Parse tag (supports single-byte and high-tag-number form).
	tagEnd = 1
	constructed = (in[0] & 0x20) != 0
	if (in[0] & 0x1f) == 0x1f {
		for {
			if tagEnd >= len(in) || tagEnd > 6 {
				return 0, false, false, false, 0, 0, errors.New("cms: malformed ASN.1 high tag")
			}
			b := in[tagEnd]
			tagEnd++
			if (b & 0x80) == 0 {
				break
			}
		}
	}
	if tagEnd >= len(in) {
		return 0, false, false, false, 0, 0, errors.New("cms: truncated ASN.1 length")
	}

	lenByte := in[tagEnd]
	pos := tagEnd + 1

	// Indefinite length (0x80): valid only on constructed elements, terminated by 0x00 0x00.
	if lenByte == 0x80 {
		if !constructed {
			return 0, false, false, false, 0, 0, errors.New("cms: indefinite length on primitive ASN.1 element")
		}
		return tagEnd, true, true, false, pos, 0, nil
	}

	// Definite length.
	if (lenByte & 0x80) == 0 {
		length = int(lenByte)
		canonical = true
	} else {
		nBytes := int(lenByte & 0x7f)
		if nBytes == 0 || nBytes > 4 || nBytes > len(in)-pos {
			return 0, false, false, false, 0, 0, errors.New("cms: invalid ASN.1 length encoding")
		}
		if nBytes == 4 && (in[pos]&0x80) != 0 {
			return 0, false, false, false, 0, 0, errors.New("cms: invalid ASN.1 length encoding")
		}
		for i := range nBytes {
			length = (length << 8) | int(in[pos+i])
		}
		canonical = length >= 128 && in[pos] != 0x00
		pos += nBytes
	}
	if length < 0 || length > len(in)-pos {
		return 0, false, false, false, 0, 0, errors.New("cms: ASN.1 element exceeds input bounds")
	}
	return tagEnd, constructed, false, canonical, pos, length, nil
}

// checkCanonicalDER validates in a single zero-allocation pass whether the root element is already
// canonical definite-length DER. Returns (false, nil, nil) if BER normalization is required.
func checkCanonicalDER(in []byte, depth int) (bool, []byte, error) {
	if depth > maxBERDepth {
		return false, nil, errors.New("cms: ASN.1 nesting depth exceeded")
	}
	_, constructed, indefinite, canonical, contentStart, length, err := parseBERHeader(in)
	if err != nil {
		return false, nil, err
	}
	if indefinite || !canonical {
		return false, nil, nil
	}
	content := in[contentStart : contentStart+length]
	rest := in[contentStart+length:]
	if !constructed {
		return true, rest, nil
	}
	cur := content
	for len(cur) > 0 {
		childCanonical, next, err := checkCanonicalDER(cur, depth+1)
		if err != nil {
			return false, nil, err
		}
		if !childCanonical {
			return false, nil, nil
		}
		cur = next
	}
	return true, rest, nil
}

// measureBER validates BER structure and records the exact DER content length of every constructed
// element in preorder so writeBER can emit canonical DER into a single buffer with zero copies.
func measureBER(in []byte, depth int, sizes *[]int) (int, []byte, error) {
	if depth > maxBERDepth {
		return 0, nil, errors.New("cms: ASN.1 nesting depth exceeded")
	}
	tagEnd, constructed, indefinite, _, contentStart, length, err := parseBERHeader(in)
	if err != nil {
		return 0, nil, err
	}
	if indefinite {
		idx := len(*sizes)
		*sizes = append(*sizes, 0)
		bodyLen := 0
		cur := in[contentStart:]
		for {
			if len(cur) < 2 {
				return 0, nil, errors.New("cms: unterminated indefinite-length ASN.1 element")
			}
			if cur[0] == 0x00 && cur[1] == 0x00 {
				cur = cur[2:]
				break
			}
			childLen, next, err := measureBER(cur, depth+1, sizes)
			if err != nil {
				return 0, nil, err
			}
			bodyLen += childLen
			cur = next
		}
		(*sizes)[idx] = bodyLen
		return tagEnd + derLenSize(bodyLen) + bodyLen, cur, nil
	}

	content := in[contentStart : contentStart+length]
	rest := in[contentStart+length:]
	if !constructed {
		return tagEnd + derLenSize(length) + length, rest, nil
	}

	idx := len(*sizes)
	*sizes = append(*sizes, 0)
	bodyLen := 0
	cur := content
	for len(cur) > 0 {
		childLen, next, err := measureBER(cur, depth+1, sizes)
		if err != nil {
			return 0, nil, err
		}
		bodyLen += childLen
		cur = next
	}
	(*sizes)[idx] = bodyLen
	return tagEnd + derLenSize(bodyLen) + bodyLen, rest, nil
}

// writeBER emits canonical DER directly into *out using the preorder body lengths computed by measureBER.
func writeBER(in []byte, sizes []int, sizeIdx *int, out *[]byte) []byte {
	tagEnd, constructed, indefinite, _, contentStart, length, _ := parseBERHeader(in)
	*out = append(*out, in[:tagEnd]...)

	if indefinite {
		bodyLen := sizes[*sizeIdx]
		*sizeIdx++
		*out = appendDERLen(*out, bodyLen)
		cur := in[contentStart:]
		for {
			if cur[0] == 0x00 && cur[1] == 0x00 {
				return cur[2:]
			}
			cur = writeBER(cur, sizes, sizeIdx, out)
		}
	}

	content := in[contentStart : contentStart+length]
	rest := in[contentStart+length:]
	if !constructed {
		*out = appendDERLen(*out, length)
		*out = append(*out, content...)
		return rest
	}

	bodyLen := sizes[*sizeIdx]
	*sizeIdx++
	*out = appendDERLen(*out, bodyLen)
	cur := content
	for len(cur) > 0 {
		cur = writeBER(cur, sizes, sizeIdx, out)
	}
	return rest
}

func derLenSize(l int) int {
	switch {
	case l < 128:
		return 1
	case l < 1<<8:
		return 2
	case l < 1<<16:
		return 3
	case l < 1<<24:
		return 4
	default:
		return 5
	}
}

func appendDERLen(out []byte, l int) []byte {
	switch {
	case l < 128:
		return append(out, byte(l))
	case l < 1<<8:
		return append(out, 0x81, byte(l))
	case l < 1<<16:
		return append(out, 0x82, byte(l>>8), byte(l))
	case l < 1<<24:
		return append(out, 0x83, byte(l>>16), byte(l>>8), byte(l))
	default:
		return append(out, 0x84, byte(l>>24), byte(l>>16), byte(l>>8), byte(l))
	}
}
