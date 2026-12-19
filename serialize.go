package m68k

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// Save state format
//
// A blob is a version byte followed by field records:
//
//	blob:  version u8 | field records
//	field: nameLen u8 | name | size u32 | data[size]
//
// All values are big-endian. Records may appear in any order. A blob is
// rejected when its version is outside [serializeMinVersion,
// serializeVersion], a field is unknown, repeated, has the wrong size or
// an out of range value, a required field is missing, or a record runs
// past the end of the blob. Every field is required except pendingVec,
// which is present only when a pending interrupt carries a vector.
//
// Serialize writes the records in stateFields order, and Deserialize reads
// a blob in that order directly. A blob in any other order is read by the
// general record parser.
//
// The state is taken at an instruction boundary. The next prefetch
// address is not stored: it is PC+4, or PC while stopped after STOP.

const (
	// serializeVersion is the version Serialize writes. Version 1 was the
	// earlier fixed layout.
	serializeVersion = 2
	// serializeMinVersion is the oldest version Deserialize accepts.
	serializeMinVersion = 2
)

// SerializeSize is the largest blob Serialize writes: the length when
// every field, including the optional pendingVec, is present. It is an
// upper bound for estimates; a blob is shorter when no vector is pending.
const SerializeSize = 342

// srValidMask holds the status register bits that exist on the 68000.
const srValidMask = 0xA71F

// Field indices into stateFields: d0-d7, a0-a7, then the rest.
const (
	fD0 = 0
	fA0 = 8
)

const (
	fPC = 16 + iota
	fSR
	fUSP
	fSSP
	fIR
	fIRQ
	fIRC
	fCycles
	fStopped
	fHalted
	fPendingIPL
	fPendingVec
	fDeficit
	numStateFields
)

// Field presence in stateFields. An optional field is written only when
// it has a value and may be absent from a blob; a required field must be
// present.
const (
	fieldRequired = false
	fieldOptional = true
)

// stateFields holds each field's name, data size and presence, in write
// order.
var stateFields = [numStateFields]struct {
	name     string
	size     int
	optional bool
}{
	{"d0", 4, fieldRequired},
	{"d1", 4, fieldRequired},
	{"d2", 4, fieldRequired},
	{"d3", 4, fieldRequired},
	{"d4", 4, fieldRequired},
	{"d5", 4, fieldRequired},
	{"d6", 4, fieldRequired},
	{"d7", 4, fieldRequired},
	{"a0", 4, fieldRequired},
	{"a1", 4, fieldRequired},
	{"a2", 4, fieldRequired},
	{"a3", 4, fieldRequired},
	{"a4", 4, fieldRequired},
	{"a5", 4, fieldRequired},
	{"a6", 4, fieldRequired},
	{"a7", 4, fieldRequired},
	{"pc", 4, fieldRequired},
	{"sr", 2, fieldRequired},
	{"usp", 4, fieldRequired},
	{"ssp", 4, fieldRequired},
	{"ir", 2, fieldRequired},
	{"irq", 2, fieldRequired},
	{"irc", 2, fieldRequired},
	{"cycles", 8, fieldRequired},
	{"stopped", 1, fieldRequired},
	{"halted", 1, fieldRequired},
	{"pendingIPL", 1, fieldRequired},
	{"pendingVec", 1, fieldOptional},
	{"deficit", 4, fieldRequired},
}

// stateValues holds the field values parsed from a blob and which fields
// were present.
type stateValues struct {
	v   [numStateFields]uint64
	has [numStateFields]bool
}

// stateHeaders holds each field's record header: nameLen, name and size.
var stateHeaders = func() [numStateFields]string {
	var h [numStateFields]string
	for i, f := range stateFields {
		b := []byte{uint8(len(f.name))}
		b = append(b, f.name...)
		b = binary.BigEndian.AppendUint32(b, uint32(f.size))
		h[i] = string(b)
	}
	return h
}()

// stateWriter appends field records. Each method writes the record of
// field f, whose size in stateFields must match the method's value size.
type stateWriter struct {
	b []byte
}

func (w *stateWriter) u8(f int, v uint8) {
	w.b = append(w.b, stateHeaders[f]...)
	w.b = append(w.b, v)
}

func (w *stateWriter) u16(f int, v uint16) {
	w.b = append(w.b, stateHeaders[f]...)
	w.b = binary.BigEndian.AppendUint16(w.b, v)
}

func (w *stateWriter) u32(f int, v uint32) {
	w.b = append(w.b, stateHeaders[f]...)
	w.b = binary.BigEndian.AppendUint32(w.b, v)
}

func (w *stateWriter) u64(f int, v uint64) {
	w.b = append(w.b, stateHeaders[f]...)
	w.b = binary.BigEndian.AppendUint64(w.b, v)
}

// Serialize returns the CPU state as a new blob of the length written,
// at most SerializeSize bytes. Fields are written in stateFields order.
// Bus references are not included.
func (c *CPU) Serialize() []byte {
	w := stateWriter{b: make([]byte, 0, SerializeSize)}
	w.b = append(w.b, serializeVersion)
	for i, v := range c.reg.D {
		w.u32(fD0+i, v)
	}
	for i, v := range c.reg.A {
		w.u32(fA0+i, v)
	}
	w.u32(fPC, c.reg.PC)
	w.u16(fSR, c.reg.SR)
	w.u32(fUSP, c.reg.USP)
	w.u32(fSSP, c.reg.SSP)
	w.u16(fIR, c.reg.IR)
	w.u16(fIRQ, c.irq)
	w.u16(fIRC, c.irc)
	w.u64(fCycles, c.cycles)
	w.u8(fStopped, boolByte(c.stopped))
	w.u8(fHalted, boolByte(c.halted))
	w.u8(fPendingIPL, c.pendingIPL)
	if c.pendingVec != nil {
		w.u8(fPendingVec, *c.pendingVec)
	}
	w.u32(fDeficit, uint32(int32(c.deficit)))
	return w.b
}

func boolByte(b bool) uint8 {
	if b {
		return 1
	}
	return 0
}

// ValidateState checks a blob without a CPU and changes nothing. It
// accepts exactly the blobs Deserialize accepts.
func ValidateState(buf []byte) error {
	_, err := parseState(buf)
	return err
}

// Deserialize restores the CPU state from a blob written by Serialize.
// The whole blob is checked first; on an error the CPU is unchanged. The
// bus is left unchanged.
func (c *CPU) Deserialize(buf []byte) error {
	s, err := parseState(buf)
	if err != nil {
		return err
	}

	for i := range c.reg.D {
		c.reg.D[i] = uint32(s.v[fD0+i])
	}
	for i := range c.reg.A {
		c.reg.A[i] = uint32(s.v[fA0+i])
	}
	c.reg.PC = uint32(s.v[fPC])
	c.reg.SR = uint16(s.v[fSR])
	c.reg.USP = uint32(s.v[fUSP])
	c.reg.SSP = uint32(s.v[fSSP])
	c.reg.IR = uint16(s.v[fIR])
	c.ir = c.reg.IR
	c.irq = uint16(s.v[fIRQ])
	c.irc = uint16(s.v[fIRC])
	c.cycles = s.v[fCycles]
	c.stopped = s.v[fStopped] != 0
	c.halted = s.v[fHalted] != 0
	c.pendingIPL = uint8(s.v[fPendingIPL])
	c.pendingVec = nil
	if s.has[fPendingVec] {
		vec := uint8(s.v[fPendingVec])
		c.pendingVec = &vec
	}
	c.deficit = int(int32(uint32(s.v[fDeficit])))

	c.au = c.reg.PC + 4
	if c.stopped {
		c.au = c.reg.PC
	}
	return nil
}

// parseState parses and checks a blob.
func parseState(buf []byte) (stateValues, error) {
	var s stateValues
	if len(buf) == 0 {
		return s, errors.New("m68k: save state is empty")
	}
	switch v := buf[0]; {
	case v > serializeVersion:
		return s, fmt.Errorf("m68k: save state version %d is from a newer go-chip-m68k (supported %d to %d)", v, serializeMinVersion, serializeVersion)
	case v < serializeMinVersion:
		return s, fmt.Errorf("m68k: save state version %d is too old (supported %d to %d)", v, serializeMinVersion, serializeVersion)
	}

	if !s.readOrdered(buf) {
		if err := s.readRecords(buf); err != nil {
			return s, err
		}
	}

	for i := range stateFields {
		if !stateFields[i].optional && !s.has[i] {
			return s, fmt.Errorf("m68k: save state field %s is missing", stateFields[i].name)
		}
	}
	if s.v[fSR]&^srValidMask != 0 {
		return s, fmt.Errorf("m68k: save state sr 0x%04X has undefined bits set", s.v[fSR])
	}
	if s.v[fStopped] > 1 {
		return s, fmt.Errorf("m68k: save state stopped is %d, want 0 or 1", s.v[fStopped])
	}
	if s.v[fHalted] > 1 {
		return s, fmt.Errorf("m68k: save state halted is %d, want 0 or 1", s.v[fHalted])
	}
	if s.v[fPendingIPL] > 7 {
		return s, fmt.Errorf("m68k: save state pendingIPL is %d, want 0 to 7", s.v[fPendingIPL])
	}
	if int32(uint32(s.v[fDeficit])) < 0 {
		return s, fmt.Errorf("m68k: save state deficit is %d, want 0 or more", int32(uint32(s.v[fDeficit])))
	}
	return s, nil
}

// stateFieldIndices maps each field name to its index in stateFields.
var stateFieldIndices = func() map[string]int {
	m := make(map[string]int, numStateFields)
	for i, f := range stateFields {
		m[f.name] = i
	}
	return m
}()

// readOrdered reads buf when its records are in stateFields order, as
// Serialize writes them, and reports whether it did. An optional field
// whose header is not next is taken as absent. Otherwise, if any record
// is out of order, unknown or malformed, s is left empty and readRecords
// does the full parse.
func (s *stateValues) readOrdered(buf []byte) bool {
	off := 1
	for f := range stateFields {
		h := stateHeaders[f]
		end := off + len(h) + stateFields[f].size
		if end <= len(buf) && string(buf[off:off+len(h)]) == h {
			s.v[f] = readValue(buf[off+len(h):], stateFields[f].size)
			s.has[f] = true
			off = end
			continue
		}
		if !stateFields[f].optional {
			*s = stateValues{}
			return false
		}
	}
	if off != len(buf) {
		*s = stateValues{}
		return false
	}
	return true
}

// readRecords reads the field records of buf one by one, in any order.
func (s *stateValues) readRecords(buf []byte) error {
	off := 1
	for off < len(buf) {
		n := int(buf[off])
		off++
		if len(buf)-off < n+4 {
			return errors.New("m68k: save state field record is truncated")
		}
		name := buf[off : off+n]
		off += n
		size := binary.BigEndian.Uint32(buf[off:])
		off += 4
		if uint64(size) > uint64(len(buf)-off) {
			return fmt.Errorf("m68k: save state field %q runs past the end", name)
		}
		data := buf[off : off+int(size)]
		off += int(size)

		i, ok := stateFieldIndices[string(name)]
		if !ok {
			return fmt.Errorf("m68k: save state field %q is unknown", name)
		}
		if s.has[i] {
			return fmt.Errorf("m68k: save state field %q is repeated", name)
		}
		f := &stateFields[i]
		if len(data) != f.size {
			return fmt.Errorf("m68k: save state field %s is %d bytes, want %d", f.name, len(data), f.size)
		}
		s.v[i] = readValue(data, f.size)
		s.has[i] = true
	}
	return nil
}

// readValue reads a big-endian value of size bytes from the start of b.
func readValue(b []byte, size int) uint64 {
	switch size {
	case 1:
		return uint64(b[0])
	case 2:
		return uint64(binary.BigEndian.Uint16(b))
	case 4:
		return uint64(binary.BigEndian.Uint32(b))
	default:
		return binary.BigEndian.Uint64(b)
	}
}
