package m68k

import (
	"bytes"
	"encoding/binary"
	"strconv"
	"testing"
)

// stateCPU returns a CPU with every saved field set to a non-zero value.
func stateCPU() *CPU {
	cpu := &CPU{bus: &testBus{}}
	for i := range cpu.reg.D {
		cpu.reg.D[i] = uint32(0x10 + i)
	}
	for i := range cpu.reg.A {
		cpu.reg.A[i] = uint32(0x20 + i)
	}
	cpu.reg.PC = 0x4000
	cpu.reg.SR = 0x2704
	cpu.reg.USP = 0x5000
	cpu.reg.SSP = 0x6000
	cpu.reg.IR = 0x4E72
	cpu.ir = 0x4E72
	cpu.irq = 0x4E71
	cpu.irc = 0x1234
	cpu.au = 0x4000
	cpu.cycles = 9999
	cpu.stopped = true
	cpu.halted = true
	cpu.pendingIPL = 5
	vec := uint8(64)
	cpu.pendingVec = &vec
	cpu.deficit = 42
	return cpu
}

// stateRecord is one field record of a blob.
type stateRecord struct {
	name string
	data []byte
}

// buildState writes a blob from a version and field records.
func buildState(version uint8, recs []stateRecord) []byte {
	b := []byte{version}
	for _, r := range recs {
		b = append(b, uint8(len(r.name)))
		b = append(b, r.name...)
		b = binary.BigEndian.AppendUint32(b, uint32(len(r.data)))
		b = append(b, r.data...)
	}
	return b
}

// parseRecords splits a blob written by Serialize into its field records.
func parseRecords(buf []byte) []stateRecord {
	var recs []stateRecord
	off := 1
	for off < len(buf) {
		n := int(buf[off])
		name := string(buf[off+1 : off+1+n])
		off += 1 + n
		size := int(binary.BigEndian.Uint32(buf[off:]))
		off += 4
		recs = append(recs, stateRecord{name, buf[off : off+size]})
		off += size
	}
	return recs
}

// withRecord returns a copy of recs with the named record's data replaced.
func withRecord(recs []stateRecord, name string, data []byte) []stateRecord {
	out := append([]stateRecord(nil), recs...)
	for i := range out {
		if out[i].name == name {
			out[i].data = data
		}
	}
	return out
}

// withoutRecord returns a copy of recs without the named record.
func withoutRecord(recs []stateRecord, name string) []stateRecord {
	var out []stateRecord
	for _, r := range recs {
		if r.name != name {
			out = append(out, r)
		}
	}
	return out
}

// plus returns a copy of recs with extra records appended.
func plus(recs []stateRecord, extra ...stateRecord) []stateRecord {
	return append(append([]stateRecord(nil), recs...), extra...)
}

// savedState is the part of a CPU covered by the save state.
type savedState struct {
	reg        Registers
	ir         uint16
	irq, irc   uint16
	au         uint32
	cycles     uint64
	stopped    bool
	halted     bool
	pendingIPL uint8
	hasVec     bool
	vec        uint8
	deficit    int
}

func snapshot(c *CPU) savedState {
	s := savedState{
		reg: c.reg, ir: c.ir, irq: c.irq, irc: c.irc, au: c.au,
		cycles: c.cycles, stopped: c.stopped, halted: c.halted,
		pendingIPL: c.pendingIPL, deficit: c.deficit,
	}
	if c.pendingVec != nil {
		s.hasVec = true
		s.vec = *c.pendingVec
	}
	return s
}

func TestSerializeSize(t *testing.T) {
	cpu := stateCPU()
	if got := len(cpu.Serialize()); got != SerializeSize {
		t.Fatalf("len with a pending vector = %d, want SerializeSize %d", got, SerializeSize)
	}
	cpu.pendingVec = nil
	if got := len(cpu.Serialize()); got != 326 {
		t.Fatalf("len without a pending vector = %d, want 326", got)
	}
}

func TestSerializeRoundTrip(t *testing.T) {
	cpu := stateCPU()
	buf := cpu.Serialize()

	bus2 := &testBus{}
	cpu2 := &CPU{bus: bus2}
	if err := cpu2.Deserialize(buf); err != nil {
		t.Fatalf("Deserialize failed: %v", err)
	}
	if cpu2.bus != bus2 {
		t.Fatal("Deserialize overwrote bus")
	}
	if got, want := snapshot(cpu2), snapshot(cpu); got != want {
		t.Errorf("state = %+v\nwant    %+v", got, want)
	}
	if !bytes.Equal(cpu2.Serialize(), buf) {
		t.Error("re-serialized blob differs")
	}
}

func TestSerializeRoundTripNilVector(t *testing.T) {
	cpu := &CPU{bus: &testBus{}}
	cpu.reg.PC = 0x1000
	cpu.reg.SR = 0x2700
	cpu.pendingIPL = 3
	vec := uint8(70)
	cpu2 := &CPU{bus: &testBus{}, pendingVec: &vec}
	if err := cpu2.Deserialize(cpu.Serialize()); err != nil {
		t.Fatalf("Deserialize failed: %v", err)
	}
	if cpu2.pendingVec != nil {
		t.Errorf("pendingVec = %d, want nil", *cpu2.pendingVec)
	}
	if cpu2.pendingIPL != 3 {
		t.Errorf("pendingIPL = %d, want 3", cpu2.pendingIPL)
	}
}

func TestSerializeDerivesPrefetchAddress(t *testing.T) {
	for _, stopped := range []bool{false, true} {
		cpu := &CPU{bus: &testBus{}}
		cpu.reg.PC = 0x2000
		cpu.reg.SR = 0x2700
		cpu.stopped = stopped
		cpu2 := &CPU{bus: &testBus{}}
		if err := cpu2.Deserialize(cpu.Serialize()); err != nil {
			t.Fatalf("Deserialize failed: %v", err)
		}
		want := uint32(0x2004)
		if stopped {
			want = 0x2000
		}
		if cpu2.au != want {
			t.Errorf("stopped=%v: au = 0x%X, want 0x%X", stopped, cpu2.au, want)
		}
	}
}

func TestSerializeResumeExecution(t *testing.T) {
	bus := &testBus{}
	pc := uint32(0x1000)
	fillNOPs(bus, pc, 10)
	cpu1 := &CPU{bus: bus}
	cpu1.SetState(Registers{PC: pc, SR: 0x2700, SSP: 0x10000})
	cpu1.Step()
	cpu1.Step()

	cpu2 := &CPU{bus: bus}
	if err := cpu2.Deserialize(cpu1.Serialize()); err != nil {
		t.Fatalf("Deserialize failed: %v", err)
	}

	c1 := cpu1.Step()
	c2 := cpu2.Step()
	if c1 != c2 {
		t.Errorf("step cycles: cpu1=%d, cpu2=%d", c1, c2)
	}
	if r1, r2 := cpu1.Registers(), cpu2.Registers(); r1 != r2 {
		t.Errorf("registers diverged:\n  cpu1=%+v\n  cpu2=%+v", r1, r2)
	}
	if cpu1.Cycles() != cpu2.Cycles() {
		t.Errorf("total cycles: cpu1=%d, cpu2=%d", cpu1.Cycles(), cpu2.Cycles())
	}
}

func TestSerializeResumeStopped(t *testing.T) {
	bus := &testBus{}
	pc := uint32(0x1000)
	writeWord(bus, pc, 0x4E72) // STOP #$2000
	writeWord(bus, pc+2, 0x2000)
	fillNOPs(bus, pc+4, 4)
	writeWord(bus, 28*4, 0x0000) // level 4 auto-vector -> 0x3000
	writeWord(bus, 28*4+2, 0x3000)
	fillNOPs(bus, 0x3000, 4)
	cpu1 := &CPU{bus: bus}
	cpu1.SetState(Registers{PC: pc, SR: 0x2700, SSP: 0x10000})
	cpu1.Step()
	if !cpu1.Stopped() {
		t.Fatal("cpu1 not stopped")
	}

	cpu2 := &CPU{bus: bus}
	if err := cpu2.Deserialize(cpu1.Serialize()); err != nil {
		t.Fatalf("Deserialize failed: %v", err)
	}
	for _, c := range []*CPU{cpu1, cpu2} {
		c.Step()
		c.RequestInterrupt(4, nil)
		c.Step()
		c.Step()
	}
	if r1, r2 := cpu1.Registers(), cpu2.Registers(); r1 != r2 {
		t.Errorf("registers diverged:\n  cpu1=%+v\n  cpu2=%+v", r1, r2)
	}
	if cpu1.Cycles() != cpu2.Cycles() {
		t.Errorf("total cycles: cpu1=%d, cpu2=%d", cpu1.Cycles(), cpu2.Cycles())
	}
	if r := cpu2.Registers(); r.PC != 0x3002 {
		t.Errorf("PC after interrupt = 0x%X, want 0x3002", r.PC)
	}
}

// rejectCases returns named blobs that must be rejected.
func rejectCases() map[string][]byte {
	good := stateCPU().Serialize()
	recs := parseRecords(good)
	u16 := func(v uint16) []byte { return binary.BigEndian.AppendUint16(nil, v) }
	u32 := func(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }
	v := uint8(serializeVersion)

	cases := map[string][]byte{
		"empty":            nil,
		"version only":     {v},
		"version 1":        buildState(1, recs),
		"newer version":    buildState(v+1, recs),
		"unknown field":    buildState(v, plus(recs, stateRecord{"x", []byte{0}})),
		"empty name":       buildState(v, plus(recs, stateRecord{"", []byte{0}})),
		"duplicate field":  buildState(v, plus(recs, recs[0])),
		"wrong size":       buildState(v, withRecord(recs, "pc", []byte{0, 0})),
		"pendingIPL 8":     buildState(v, withRecord(recs, "pendingIPL", []byte{8})),
		"stopped 2":        buildState(v, withRecord(recs, "stopped", []byte{2})),
		"halted 2":         buildState(v, withRecord(recs, "halted", []byte{2})),
		"sr undefined bit": buildState(v, withRecord(recs, "sr", u16(0x2720))),
		"negative deficit": buildState(v, withRecord(recs, "deficit", u32(0xFFFFFFFF))),
		"size past end":    append(buildState(v, recs), 2, 'p', 'c', 0xFF, 0xFF, 0xFF, 0xFF),
	}
	for _, r := range recs {
		if r.name != "pendingVec" {
			cases["missing "+r.name] = buildState(v, withoutRecord(recs, r.name))
		}
	}
	for n := 1; n < len(good); n++ {
		cases["truncated "+strconv.Itoa(n)] = good[:n]
	}
	return cases
}

func TestDeserializeRejects(t *testing.T) {
	for name, buf := range rejectCases() {
		cpu := stateCPU()
		before := snapshot(cpu)
		if err := cpu.Deserialize(buf); err == nil {
			t.Errorf("%s: Deserialize accepted", name)
		}
		if snapshot(cpu) != before {
			t.Errorf("%s: Deserialize changed the CPU on error", name)
		}
		if err := ValidateState(buf); err == nil {
			t.Errorf("%s: ValidateState accepted", name)
		}
	}
}

func TestValidateStateAccepts(t *testing.T) {
	cpu := stateCPU()
	if err := ValidateState(cpu.Serialize()); err != nil {
		t.Errorf("with vector: %v", err)
	}
	cpu.pendingVec = nil
	if err := ValidateState(cpu.Serialize()); err != nil {
		t.Errorf("without vector: %v", err)
	}
}

func TestDeserializeFieldOrder(t *testing.T) {
	cpu := stateCPU()
	recs := parseRecords(cpu.Serialize())
	for i, j := 0, len(recs)-1; i < j; i, j = i+1, j-1 {
		recs[i], recs[j] = recs[j], recs[i]
	}
	cpu2 := &CPU{bus: &testBus{}}
	if err := cpu2.Deserialize(buildState(serializeVersion, recs)); err != nil {
		t.Fatalf("Deserialize failed: %v", err)
	}
	if snapshot(cpu2) != snapshot(cpu) {
		t.Error("reordered fields restored a different state")
	}
}

// changeField changes the CPU value saved in field f to another valid value.
func changeField(t *testing.T, c *CPU, f int) {
	t.Helper()
	switch {
	case f < fA0:
		c.reg.D[f-fD0] ^= 0x80000001
		return
	case f < fPC:
		c.reg.A[f-fA0] ^= 0x80000001
		return
	}
	switch f {
	case fPC:
		c.reg.PC ^= 0x80000001
	case fSR:
		c.reg.SR ^= 0x8001
	case fUSP:
		c.reg.USP ^= 0x80000001
	case fSSP:
		c.reg.SSP ^= 0x80000001
	case fIR:
		c.reg.IR ^= 0x8001
	case fIRQ:
		c.irq ^= 0x8001
	case fIRC:
		c.irc ^= 0x8001
	case fCycles:
		c.cycles ^= 0x8000000000000001
	case fStopped:
		c.stopped = !c.stopped
	case fHalted:
		c.halted = !c.halted
	case fPendingIPL:
		c.pendingIPL ^= 1
	case fPendingVec:
		v := *c.pendingVec ^ 0x81
		c.pendingVec = &v
	case fDeficit:
		c.deficit ^= 0x40000001
	default:
		t.Fatalf("changeField: no case for field %d", f)
	}
}

// valueRange returns the byte range of the named field's value in a blob
// written by Serialize.
func valueRange(buf []byte, name string) (int, int) {
	off := 1
	for off < len(buf) {
		n := int(buf[off])
		rec := string(buf[off+1 : off+1+n])
		off += 1 + n
		size := int(binary.BigEndian.Uint32(buf[off:]))
		off += 4
		if rec == name {
			return off, off + size
		}
		off += size
	}
	return -1, -1
}

func TestSerializeWritesEachField(t *testing.T) {
	base := stateCPU().Serialize()
	for f := range stateFields {
		name := stateFields[f].name
		cpu := stateCPU()
		changeField(t, cpu, f)
		buf := cpu.Serialize()
		if len(buf) != len(base) {
			t.Errorf("%s: length %d, want %d", name, len(buf), len(base))
			continue
		}
		start, end := valueRange(base, name)
		if start < 0 {
			t.Errorf("%s: not written", name)
			continue
		}
		if end-start != stateFields[f].size {
			t.Errorf("%s: %d value bytes, want %d", name, end-start, stateFields[f].size)
		}
		if bytes.Equal(buf[start:end], base[start:end]) {
			t.Errorf("%s: value bytes unchanged", name)
		}
		if !bytes.Equal(buf[:start], base[:start]) || !bytes.Equal(buf[end:], base[end:]) {
			t.Errorf("%s: bytes outside its value changed", name)
		}
	}
}

func TestDeserializeOrderedPath(t *testing.T) {
	withVec := stateCPU()
	noVec := stateCPU()
	noVec.pendingVec = nil
	for _, c := range []*CPU{withVec, noVec} {
		buf := c.Serialize()
		var fast, full stateValues
		if !fast.readOrdered(buf) {
			t.Fatalf("vector=%v: Serialize output did not take the ordered path", c.pendingVec != nil)
		}
		if err := full.readRecords(buf); err != nil {
			t.Fatalf("vector=%v: readRecords: %v", c.pendingVec != nil, err)
		}
		if fast != full {
			t.Errorf("vector=%v: ordered path %+v\nrecord parser %+v", c.pendingVec != nil, fast, full)
		}
	}
}

func TestDeserializeOptionalFieldsAbsent(t *testing.T) {
	recs := parseRecords(stateCPU().Serialize())
	for f := range stateFields {
		if !stateFields[f].optional {
			continue
		}
		name := stateFields[f].name
		buf := buildState(serializeVersion, withoutRecord(recs, name))
		var s stateValues
		if !s.readOrdered(buf) {
			t.Errorf("%s absent: ordered path not taken", name)
		}
		if s.has[f] {
			t.Errorf("%s absent: read as present", name)
		}
		if err := ValidateState(buf); err != nil {
			t.Errorf("%s absent: %v", name, err)
		}
	}
}

func FuzzDeserialize(f *testing.F) {
	f.Add(stateCPU().Serialize())
	c := stateCPU()
	c.pendingVec = nil
	f.Add(c.Serialize())
	f.Add([]byte{})
	f.Add([]byte{1})
	f.Fuzz(func(t *testing.T, buf []byte) {
		cpu := &CPU{}
		err := cpu.Deserialize(buf)
		if verr := ValidateState(buf); (err == nil) != (verr == nil) {
			t.Fatalf("Deserialize err=%v, ValidateState err=%v", err, verr)
		}
		if err != nil {
			return
		}
		cpu2 := &CPU{}
		if err := cpu2.Deserialize(cpu.Serialize()); err != nil {
			t.Fatalf("re-serialized blob rejected: %v", err)
		}
		if snapshot(cpu2) != snapshot(cpu) {
			t.Fatal("re-serialized blob restored a different state")
		}
	})
}

func BenchmarkSerialize(b *testing.B) {
	cpu := stateCPU()
	for b.Loop() {
		_ = cpu.Serialize()
	}
}

func BenchmarkDeserialize(b *testing.B) {
	cpu := stateCPU()
	buf := cpu.Serialize()
	for b.Loop() {
		_ = cpu.Deserialize(buf)
	}
}
