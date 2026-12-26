package m68k

import "math/bits"

func init() {
	registerMOVE()
	registerMOVEA()
	registerMOVEQ()
	registerMOVEP()
	registerLEA()
	registerPEA()
	registerMOVEM()
	registerEXG()
	registerSWAP()
}

// registerMOVE registers all MOVE.B/W/L opcodes.
// Encoding: 00SS DDDd ddss ssss
//
//	SS = size (01=B, 11=W, 10=L)
//	DDD/ddd = destination reg/mode (note: reversed from source)
//	sss/ssssss = source mode/reg
func registerMOVE() {
	for _, szBits := range []uint16{0x1000, 0x2000, 0x3000} {
		for dstMode := uint16(0); dstMode < 8; dstMode++ {
			// Destination cannot be An direct (mode 1) or PC-relative/immediate
			if dstMode == 1 {
				continue
			}
			for dstReg := uint16(0); dstReg < 8; dstReg++ {
				if dstMode == 7 && dstReg > 1 {
					continue
				}
				for srcMode := uint16(0); srcMode < 8; srcMode++ {
					// Source cannot be An direct (mode 1) for a byte move
					if srcMode == 1 && szBits == 0x1000 {
						continue
					}
					for srcReg := uint16(0); srcReg < 8; srcReg++ {
						if srcMode == 7 && srcReg > 4 {
							continue
						}
						opcode := szBits | dstReg<<9 | dstMode<<6 | srcMode<<3 | srcReg
						opcodeTable[opcode] = makeMOVE(srcMode, srcReg, dstMode, dstReg)
					}
				}
			}
		}
	}
}

// moveLongFlags says which flags a long MOVE has set when its write is
// made, as an address error on the write shows.
type moveLongFlags int

const (
	// moveFlagsOld: none yet (register or immediate source).
	moveFlagsOld moveLongFlags = iota
	// moveFlagsLow: N and Z of the low word, V and C clear (memory source
	// to (An), (An)+ or (xxx).L).
	moveFlagsLow
	// moveFlagsFull: the final flags (memory source to (d16,An),
	// (d8,An,Xn) or (xxx).W; register or immediate source to (xxx).W or
	// (xxx).L).
	moveFlagsFull
	// moveFlagsNZ: N and Z of the value, V and C unchanged (register or
	// immediate source to (d16,An) or (d8,An,Xn)).
	moveFlagsNZ
)

// moveLongFlagsFor returns the long MOVE flag state at the write for the
// source and destination modes.
func moveLongFlagsFor(srcMode, srcReg, dstMode, dstReg uint16) moveLongFlags {
	memSrc := srcMode >= 2 && !(srcMode == 7 && srcReg == 4)
	switch {
	case memSrc && (dstMode == 5 || dstMode == 6 || dstMode == 7 && dstReg == 0):
		return moveFlagsFull
	case memSrc:
		return moveFlagsLow
	case dstMode == 5 || dstMode == 6:
		return moveFlagsNZ
	case dstMode == 7:
		return moveFlagsFull
	}
	return moveFlagsOld
}

// moveWrite writes a MOVE result to memory and sets the flags. For byte
// and word the flags are set before the write; for a long, lf gives what
// is set before it.
func (c *CPU) moveWrite(sz size, addr, val uint32, lf moveLongFlags) {
	if sz != sizeLong || lf == moveFlagsFull {
		c.setFlagsLogical(val, sz)
		c.writeBus(sz, addr, val)
		return
	}
	switch lf {
	case moveFlagsLow:
		c.setFlagsLogical(val&0xFFFF, sizeWord)
	case moveFlagsNZ:
		vc := c.reg.SR & (flagV | flagC)
		c.setFlagsLogical(val, sz)
		c.reg.SR |= vc
	}
	c.writeBus(sz, addr, val)
	c.setFlagsLogical(val, sz)
}

// makeMOVE builds MOVE. The source operand is read first; an address
// error in the destination phase stacks the prefetch address as it was at
// the end of the source phase.
func makeMOVE(srcMode, srcReg, dstMode, dstReg uint16) opFunc {
	read := makeEARead(srcMode, srcReg)
	lf := moveLongFlagsFor(srcMode, srcReg, dstMode, dstReg)

	switch {
	case dstMode == 0:
		return func(c *CPU) {
			sz := moveSizeMap[(c.ir>>12)&3]
			val := read(c, sz)
			mask := sz.Mask()
			c.reg.D[dstReg] = (c.reg.D[dstReg] & ^mask) | (val & mask)
			c.setFlagsLogical(val, sz)
		}
	case dstMode == 3:
		// (An)+: the increment is made after the write, so a faulting
		// write leaves An unchanged.
		return func(c *CPU) {
			sz := moveSizeMap[(c.ir>>12)&3]
			val := read(c, sz)
			c.faultPC = c.au
			c.moveWrite(sz, c.reg.A[dstReg], val, lf)
			c.reg.A[dstReg] += incSize(dstReg, sz)
		}
	case dstMode == 4:
		// -(An): the final prefetch read comes before the write, and a
		// long is written low word first. For a long the next instruction
		// word reaches IR only after the writes.
		return func(c *CPU) {
			sz := moveSizeMap[(c.ir>>12)&3]
			val := read(c, sz)
			c.faultPC = c.au
			if sz != sizeLong {
				c.prefetchNext()
				c.reg.A[dstReg] -= incSize(dstReg, sz)
				c.setFlagsLogical(val, sz)
				c.writeBus(sz, c.reg.A[dstReg], val)
				return
			}
			next := c.read16(c.au, c.fcProgram(), true)
			c.au += 2
			c.setFlagsLogical(val, sz)
			c.writeBusLowFirst(sz, c.reg.A[dstReg]-4, val)
			c.reg.A[dstReg] -= 4
			c.irq, c.irc = c.irc, next
			c.npDone = true
		}
	case dstMode == 7 && dstReg == 1 && (srcMode < 2 || srcMode == 7 && srcReg == 4):
		// (xxx).l from a register or immediate: both address words are
		// taken before the write, and an address error stacks the prefetch
		// address after the first.
		return func(c *CPU) {
			sz := moveSizeMap[(c.ir>>12)&3]
			val := read(c, sz)
			hi := c.fetchPC()
			c.faultPC = c.au
			lo := c.fetchPC()
			c.moveWrite(sz, uint32(hi)<<16|uint32(lo), val, lf)
		}
	case dstMode == 7 && dstReg == 1:
		// (xxx).l from memory: the write comes between taking the second
		// address word and refilling the queue.
		return func(c *CPU) {
			sz := moveSizeMap[(c.ir>>12)&3]
			val := read(c, sz)
			c.faultPC = c.au
			hi := c.fetchPC()
			addr := uint32(hi)<<16 | uint32(c.irc)
			c.moveWrite(sz, addr, val, lf)
			c.refill()
		}
	}
	dstAddr := makeEAMemAddr(dstMode, dstReg)
	return func(c *CPU) {
		sz := moveSizeMap[(c.ir>>12)&3]
		val := read(c, sz)
		c.faultPC = c.au
		a := dstAddr(c, sz)
		c.moveWrite(sz, a, val, lf)
	}
}

// moveSizeMap maps the MOVE size encoding to Size.
// MOVE uses non-standard encoding: 01=Byte, 11=Word, 10=Long.
var moveSizeMap = [4]size{0, sizeByte, sizeLong, sizeWord}

// registerMOVEA registers MOVEA.W and MOVEA.L opcodes.
// Encoding: 00SS DDD0 01ss ssss (destination mode = 001 = An)
func registerMOVEA() {
	for _, szBits := range []uint16{0x2000, 0x3000} {
		for dstReg := uint16(0); dstReg < 8; dstReg++ {
			for srcMode := uint16(0); srcMode < 8; srcMode++ {
				for srcReg := uint16(0); srcReg < 8; srcReg++ {
					if srcMode == 7 && srcReg > 4 {
						continue
					}
					opcode := szBits | dstReg<<9 | 1<<6 | srcMode<<3 | srcReg
					opcodeTable[opcode] = makeMOVEA(dstReg, srcMode, srcReg)
				}
			}
		}
	}
}

func makeMOVEA(an, srcMode, srcReg uint16) opFunc {
	read := makeEARead(srcMode, srcReg)
	return func(c *CPU) {
		sz := moveSizeMap[(c.ir>>12)&3]
		val := read(c, sz)
		if sz == sizeWord {
			val = uint32(int32(int16(val)))
		}
		c.reg.A[an] = val
		// MOVEA does not affect condition codes
	}
}

// registerMOVEQ registers MOVEQ #imm8,Dn.
// Encoding: 0111 DDD0 dddddddd
func registerMOVEQ() {
	for dn := uint16(0); dn < 8; dn++ {
		for data := uint16(0); data < 256; data++ {
			opcode := 0x7000 | dn<<9 | data
			opcodeTable[opcode] = opMOVEQ
		}
	}
}

func opMOVEQ(c *CPU) {
	dn := (c.ir >> 9) & 7
	data := int8(c.ir & 0xFF) // sign-extend to 8 bits
	c.reg.D[dn] = uint32(int32(data))
	c.setFlagsLogical(c.reg.D[dn], sizeLong)
}

// registerLEA registers LEA <ea>,An.
// Encoding: 0100 AAA1 11ss ssss (only control addressing modes)
func registerLEA() {
	for an := uint16(0); an < 8; an++ {
		for srcMode := uint16(2); srcMode < 8; srcMode++ {
			// Only control modes: (An), d16(An), d8(An,Xn), abs.W, abs.L, d16(PC), d8(PC,Xn)
			if srcMode == 3 || srcMode == 4 {
				continue // (An)+ and -(An) are not control modes
			}
			for srcReg := uint16(0); srcReg < 8; srcReg++ {
				if srcMode == 7 && srcReg > 3 {
					continue
				}
				opcode := 0x41C0 | an<<9 | srcMode<<3 | srcReg
				opcodeTable[opcode] = makeLEA(an, srcMode, srcReg)
			}
		}
	}
}

// makeLEA builds LEA. The index modes take 2 internal clocks before and
// after the extension word.
func makeLEA(an, srcMode, srcReg uint16) opFunc {
	addr := makeEAMemAddr(srcMode, srcReg)
	if srcMode == 6 || srcMode == 7 && srcReg == 3 {
		return func(c *CPU) {
			a := addr(c, sizeLong)
			c.idle(2)
			c.reg.A[an] = a
		}
	}
	return func(c *CPU) {
		c.reg.A[an] = addr(c, sizeLong)
	}
}

// registerPEA registers PEA <ea>.
// Encoding: 0100 1000 01ss ssss (only control addressing modes)
func registerPEA() {
	for srcMode := uint16(2); srcMode < 8; srcMode++ {
		if srcMode == 3 || srcMode == 4 {
			continue
		}
		for srcReg := uint16(0); srcReg < 8; srcReg++ {
			if srcMode == 7 && srcReg > 3 {
				continue
			}
			opcode := 0x4840 | srcMode<<3 | srcReg
			opcodeTable[opcode] = makePEA(srcMode, srcReg)
		}
	}
}

// makePEA builds PEA. The address is pushed high word first. The final
// prefetch comes before the writes, except for the absolute modes where it
// follows them; the index modes take 2 internal clocks before and after the
// extension word.
func makePEA(srcMode, srcReg uint16) opFunc {
	addr := makeEAMemAddr(srcMode, srcReg)
	index := srcMode == 6 || srcMode == 7 && srcReg == 3
	abs := srcMode == 7 && srcReg < 2
	return func(c *CPU) {
		a := addr(c, sizeLong)
		if index {
			c.idle(2)
		}
		if !abs {
			c.prefetchNext()
		}
		c.reg.A[7] -= 4
		c.writeBus(sizeLong, c.reg.A[7], a)
	}
}

// registerMOVEM registers MOVEM.W and MOVEM.L (register to memory and memory to register).
// Encoding: 0100 1D00 1Sss ssss  D=direction(0=reg-to-mem,1=mem-to-reg), S=size(0=W,1=L)
func registerMOVEM() {
	for dir := uint16(0); dir < 2; dir++ {
		for szBit := uint16(0); szBit < 2; szBit++ {
			for mode := uint16(2); mode < 8; mode++ {
				// Reg-to-mem: (An), -(An), d16(An), d8(An,Xn), abs.W, abs.L
				// Mem-to-reg: (An), (An)+, d16(An), d8(An,Xn), abs.W, abs.L, d16(PC), d8(PC,Xn)
				if dir == 0 && mode == 3 {
					continue // (An)+ not valid for reg-to-mem
				}
				if dir == 1 && mode == 4 {
					continue // -(An) not valid for mem-to-reg
				}
				if mode == 1 {
					continue
				}
				for reg := uint16(0); reg < 8; reg++ {
					if mode == 7 {
						if dir == 0 && reg > 1 {
							continue
						}
						if dir == 1 && reg > 3 {
							continue
						}
					}
					opcode := 0x4880 | dir<<10 | szBit<<6 | mode<<3 | reg
					opcodeTable[opcode] = makeMOVEM(dir, mode, reg)
				}
			}
		}
	}
}

// movemReg returns a pointer to register i of a MOVEM list (0-7 D0-D7,
// 8-15 A0-A7).
func (c *CPU) movemReg(i int) *uint32 {
	if i < 8 {
		return &c.reg.D[i]
	}
	return &c.reg.A[i-8]
}

// makeMOVEM: the mask word, the EA extension words (the index modes take
// 2 internal clocks before theirs), the transfers, then the final
// prefetch. Register to memory: `p <ea> w... p`; -(An) writes from A7
// down to D0 at descending addresses, a long low word first, stores the
// initial value of An and updates An after the writes. Memory to register:
// `p <ea> r... r p` with one extra word read past the last register; a
// word is sign extended; (An)+ sets An to the address after the last
// register; the PC relative modes read program space. An address error
// (the first access: every address has the same parity) stacks the
// prefetch address after the EA and leaves every register unchanged. The
// shared parity lets one check, made through read16 or write16 to raise the
// fault, cover the list; the transfers then make their bus cycles directly.
func makeMOVEM(dir, mode, reg uint16) opFunc {
	var ea eaAddrFunc
	if mode != 3 && mode != 4 {
		ea = makeEAMemAddr(mode, reg)
	}
	pcRel := mode == 7 && reg >= 2
	return func(c *CPU) {
		sz := sizeWord
		if (c.ir>>6)&1 != 0 {
			sz = sizeLong
		}
		mask := c.fetchPC()

		if mode == 4 {
			c.faultPC = c.au
			addr := c.reg.A[reg]
			fc := c.fcData()
			if addr&1 != 0 && mask != 0 {
				c.write16(addr-2, 0, fc)
			}
			c.fc = fc
			for ; mask != 0; mask &= mask - 1 {
				val := *c.movemReg(15 - bits.TrailingZeros16(mask))
				addr -= 2
				c.bus.Write16(addr&0xFFFFFF, uint16(val))
				c.cycles += busCycleClocks
				if sz == sizeLong {
					addr -= 2
					c.bus.Write16(addr&0xFFFFFF, uint16(val>>16))
					c.cycles += busCycleClocks
				}
			}
			c.reg.A[reg] = addr
			return
		}

		addr := c.reg.A[reg]
		if ea != nil {
			addr = ea(c, sz)
		}
		c.faultPC = c.au
		fc := c.fcData()

		if dir == 0 {
			if addr&1 != 0 && mask != 0 {
				c.write16(addr, 0, fc)
			}
			c.fc = fc
			for ; mask != 0; mask &= mask - 1 {
				val := *c.movemReg(bits.TrailingZeros16(mask))
				if sz == sizeLong {
					c.bus.Write16(addr&0xFFFFFF, uint16(val>>16))
					c.cycles += busCycleClocks
					addr += 2
				}
				c.bus.Write16(addr&0xFFFFFF, uint16(val))
				c.cycles += busCycleClocks
				addr += 2
			}
			return
		}

		if pcRel {
			fc = c.fcProgram()
		}
		if addr&1 != 0 {
			c.read16(addr, fc, false)
		}
		c.fc = fc
		for ; mask != 0; mask &= mask - 1 {
			w := c.bus.Read16(addr & 0xFFFFFF)
			c.cycles += busCycleClocks
			addr += 2
			val := uint32(int32(int16(w)))
			if sz == sizeLong {
				val = uint32(w)<<16 | uint32(c.bus.Read16(addr&0xFFFFFF))
				c.cycles += busCycleClocks
				addr += 2
			}
			*c.movemReg(bits.TrailingZeros16(mask)) = val
		}
		c.read16(addr, fc, false)
		if mode == 3 {
			c.reg.A[reg] = addr
		}
	}
}

// registerEXG registers EXG Dx,Dy / EXG Ax,Ay / EXG Dx,Ay.
// Encoding: 1100 XXX1 MMMM MYYY
func registerEXG() {
	for rx := uint16(0); rx < 8; rx++ {
		for ry := uint16(0); ry < 8; ry++ {
			// Data-Data: mode = 01000
			opcodeTable[0xC100|rx<<9|0x40|ry] = opEXG
			// Addr-Addr: mode = 01001
			opcodeTable[0xC100|rx<<9|0x48|ry] = opEXG
			// Data-Addr: mode = 10001
			opcodeTable[0xC100|rx<<9|0x88|ry] = opEXG
		}
	}
}

func opEXG(c *CPU) {
	rx := (c.ir >> 9) & 7
	ry := c.ir & 7
	opmode := (c.ir >> 3) & 0x1F

	switch opmode {
	case 0x08: // Data-Data
		c.reg.D[rx], c.reg.D[ry] = c.reg.D[ry], c.reg.D[rx]
	case 0x09: // Addr-Addr
		c.reg.A[rx], c.reg.A[ry] = c.reg.A[ry], c.reg.A[rx]
	case 0x11: // Data-Addr
		c.reg.D[rx], c.reg.A[ry] = c.reg.A[ry], c.reg.D[rx]
	}

	// The final prefetch, then 2 internal clocks.
	c.prefetchNext()
	c.idle(2)
}

// registerSWAP registers SWAP Dn.
// Encoding: 0100 1000 0100 0DDD
func registerSWAP() {
	for dn := uint16(0); dn < 8; dn++ {
		opcodeTable[0x4840|dn] = opSWAP
	}
}

func opSWAP(c *CPU) {
	dn := c.ir & 7
	val := c.reg.D[dn]
	c.reg.D[dn] = (val>>16)&0xFFFF | (val&0xFFFF)<<16
	c.setFlagsLogical(c.reg.D[dn], sizeLong)
}

// registerMOVEP registers MOVEP.W and MOVEP.L opcodes.
// Encoding: 0000 DDD OOO 001 AAA + 16-bit displacement
//
//	OOO=100: MOVEP.W (An),Dn   101: MOVEP.L (An),Dn
//	OOO=110: MOVEP.W Dn,(An)   111: MOVEP.L Dn,(An)
func registerMOVEP() {
	for dn := uint16(0); dn < 8; dn++ {
		for an := uint16(0); an < 8; an++ {
			opcodeTable[0x0108|dn<<9|an] = opMOVEP // W, mem->reg
			opcodeTable[0x0148|dn<<9|an] = opMOVEP // L, mem->reg
			opcodeTable[0x0188|dn<<9|an] = opMOVEP // W, reg->mem
			opcodeTable[0x01C8|dn<<9|an] = opMOVEP // L, reg->mem
		}
	}
}

// opMOVEP: the displacement word, the byte accesses at even offsets, high
// byte first, then the final prefetch (`p r r p`, long `p r r r r p`).
func opMOVEP(c *CPU) {
	dn := (c.ir >> 9) & 7
	an := c.ir & 7
	opmode := (c.ir >> 6) & 7
	disp := int16(c.fetchPC())
	addr := uint32(int32(c.reg.A[an]) + int32(disp))

	switch opmode {
	case 4: // MOVEP.W mem->reg
		b0 := c.readBus(sizeByte, addr)
		b1 := c.readBus(sizeByte, addr+2)
		val := (b0 << 8) | b1
		c.reg.D[dn] = (c.reg.D[dn] & 0xFFFF0000) | (val & 0xFFFF)
	case 5: // MOVEP.L mem->reg
		b0 := c.readBus(sizeByte, addr)
		b1 := c.readBus(sizeByte, addr+2)
		b2 := c.readBus(sizeByte, addr+4)
		b3 := c.readBus(sizeByte, addr+6)
		c.reg.D[dn] = (b0 << 24) | (b1 << 16) | (b2 << 8) | b3
	case 6: // MOVEP.W reg->mem
		val := c.reg.D[dn]
		c.writeBus(sizeByte, addr, (val>>8)&0xFF)
		c.writeBus(sizeByte, addr+2, val&0xFF)
	case 7: // MOVEP.L reg->mem
		val := c.reg.D[dn]
		c.writeBus(sizeByte, addr, (val>>24)&0xFF)
		c.writeBus(sizeByte, addr+2, (val>>16)&0xFF)
		c.writeBus(sizeByte, addr+4, (val>>8)&0xFF)
		c.writeBus(sizeByte, addr+6, val&0xFF)
	}
	// MOVEP does not affect condition codes
}
