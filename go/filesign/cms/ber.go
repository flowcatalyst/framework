package cms

import (
	"errors"
	"fmt"
)

const maxBERDepth = 64

// berToDER converts BER-encoded ASN.1 (including indefinite-length encodings emitted by
// streaming CMS signers such as SAP SSF and `openssl cms -sign -stream`) into definite-length DER.
// Definite-length DER passes through unchanged.
func berToDER(in []byte) ([]byte, error) {
	out, rest, err := normalizeBERElement(in, 0)
	if err != nil {
		return nil, err
	}
	if len(rest) != 0 {
		return nil, fmt.Errorf("cms: trailing bytes after ASN.1 structure (%d bytes)", len(rest))
	}
	return out, nil
}

func normalizeBERElement(in []byte, depth int) ([]byte, []byte, error) {
	if depth > maxBERDepth {
		return nil, nil, errors.New("cms: ASN.1 nesting depth exceeded")
	}
	if len(in) < 2 {
		return nil, nil, errors.New("cms: truncated ASN.1 element")
	}

	// Parse tag (supports single-byte and high-tag-number form).
	tagEnd := 1
	constructed := (in[0] & 0x20) != 0
	if (in[0] & 0x1f) == 0x1f {
		for {
			if tagEnd >= len(in) || tagEnd > 6 {
				return nil, nil, errors.New("cms: malformed ASN.1 high tag")
			}
			b := in[tagEnd]
			tagEnd++
			if (b & 0x80) == 0 {
				break
			}
		}
	}
	tagBytes := in[:tagEnd]
	if tagEnd >= len(in) {
		return nil, nil, errors.New("cms: truncated ASN.1 length")
	}

	lenByte := in[tagEnd]
	pos := tagEnd + 1

	// Indefinite length (0x80): valid only on constructed elements, terminated by 0x00 0x00.
	if lenByte == 0x80 {
		if !constructed {
			return nil, nil, errors.New("cms: indefinite length on primitive ASN.1 element")
		}
		var body []byte
		cur := in[pos:]
		for {
			if len(cur) < 2 {
				return nil, nil, errors.New("cms: unterminated indefinite-length ASN.1 element")
			}
			if cur[0] == 0x00 && cur[1] == 0x00 {
				cur = cur[2:]
				break
			}
			child, next, err := normalizeBERElement(cur, depth+1)
			if err != nil {
				return nil, nil, err
			}
			body = append(body, child...)
			cur = next
		}
		return appendTagLenBody(tagBytes, body), cur, nil
	}

	// Definite length.
	var length int
	if (lenByte & 0x80) == 0 {
		length = int(lenByte)
	} else {
		nBytes := int(lenByte & 0x7f)
		if nBytes == 0 || nBytes > 4 || pos+nBytes > len(in) {
			return nil, nil, errors.New("cms: invalid ASN.1 length encoding")
		}
		for i := range nBytes {
			length = (length << 8) | int(in[pos+i])
		}
		pos += nBytes
	}
	if length < 0 || pos+length > len(in) {
		return nil, nil, errors.New("cms: ASN.1 element exceeds input bounds")
	}

	content := in[pos : pos+length]
	rest := in[pos+length:]

	if !constructed {
		// Primitive: emit canonical definite length.
		return appendTagLenBody(tagBytes, content), rest, nil
	}

	// Constructed: normalize children recursively (in case an inner element uses indefinite length).
	var body []byte
	cur := content
	for len(cur) > 0 {
		child, next, err := normalizeBERElement(cur, depth+1)
		if err != nil {
			return nil, nil, err
		}
		body = append(body, child...)
		cur = next
	}
	return appendTagLenBody(tagBytes, body), rest, nil
}

func appendTagLenBody(tag, body []byte) []byte {
	l := len(body)
	var lenBuf [5]byte
	var lenBytes []byte
	switch {
	case l < 128:
		lenBuf[0] = byte(l)
		lenBytes = lenBuf[:1]
	case l < 1<<8:
		lenBuf[0] = 0x81
		lenBuf[1] = byte(l)
		lenBytes = lenBuf[:2]
	case l < 1<<16:
		lenBuf[0] = 0x82
		lenBuf[1] = byte(l >> 8)
		lenBuf[2] = byte(l)
		lenBytes = lenBuf[:3]
	case l < 1<<24:
		lenBuf[0] = 0x83
		lenBuf[1] = byte(l >> 16)
		lenBuf[2] = byte(l >> 8)
		lenBuf[3] = byte(l)
		lenBytes = lenBuf[:4]
	default:
		lenBuf[0] = 0x84
		lenBuf[1] = byte(l >> 24)
		lenBuf[2] = byte(l >> 16)
		lenBuf[3] = byte(l >> 8)
		lenBuf[4] = byte(l)
		lenBytes = lenBuf[:5]
	}
	out := make([]byte, 0, len(tag)+len(lenBytes)+len(body))
	out = append(out, tag...)
	out = append(out, lenBytes...)
	out = append(out, body...)
	return out
}
