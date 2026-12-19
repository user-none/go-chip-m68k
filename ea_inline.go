package m68k

// eaReadFunc reads a value from a pre-resolved effective address.
type eaReadFunc func(c *CPU, sz size) uint32

// eaAddrFunc computes a memory effective address.
type eaAddrFunc func(c *CPU, sz size) uint32

// incSize returns the postincrement / predecrement step: the operand size,
// except a byte through A7 steps by 2 to keep the stack word aligned.
func incSize(reg uint16, sz size) uint32 {
	if reg == 7 && sz == sizeByte {
		return 2
	}
	return uint32(sz)
}

// makeEARead returns a closure that reads from the given EA mode/reg.
// The mode/reg are baked into the closure, eliminating the resolveEA
// and ea.read switch dispatches at execution time.
//
// For an address error on the operand read, the stacked PC (faultPC) is
// the instruction address + 2 except: (xxx).W and (xxx).L stack the
// address after their address words, and -(An) byte and word stack the
// prefetch address. A postincrement is not made when the read faults.
func makeEARead(mode, reg uint16) eaReadFunc {
	switch mode {
	case 0:
		return func(c *CPU, sz size) uint32 { return c.reg.D[reg] & sz.Mask() }
	case 1:
		return func(c *CPU, sz size) uint32 { return c.reg.A[reg] & sz.Mask() }
	case 2:
		return func(c *CPU, sz size) uint32 { return c.readBus(sz, c.reg.A[reg]) }
	case 3:
		// A byte or word postincrement is made before the read; a long
		// one after both words, so a faulting long read leaves An.
		return func(c *CPU, sz size) uint32 {
			addr := c.reg.A[reg]
			if sz != sizeLong {
				c.reg.A[reg] += incSize(reg, sz)
				return c.readBus(sz, addr)
			}
			v := c.readBus(sz, addr)
			c.reg.A[reg] += 4
			return v
		}
	case 4:
		return func(c *CPU, sz size) uint32 {
			c.idle(2)
			if sz != sizeLong {
				c.faultPC = c.au
			}
			c.reg.A[reg] -= incSize(reg, sz)
			return c.readBus(sz, c.reg.A[reg])
		}
	case 5:
		return func(c *CPU, sz size) uint32 {
			disp := int16(c.fetchPC())
			return c.readBus(sz, uint32(int32(c.reg.A[reg])+int32(disp)))
		}
	case 6:
		return func(c *CPU, sz size) uint32 {
			c.idle(2)
			ext := c.fetchPC()
			return c.readBus(sz, c.calcIndex(c.reg.A[reg], ext))
		}
	case 7:
		switch reg {
		case 0:
			return func(c *CPU, sz size) uint32 {
				addr := int16(c.fetchPC())
				c.faultPC = c.au - 2
				return c.readBus(sz, uint32(int32(addr)))
			}
		case 1:
			return func(c *CPU, sz size) uint32 {
				addr := c.fetchPCLong()
				c.faultPC = c.au - 2
				return c.readBus(sz, addr)
			}
		case 2:
			return func(c *CPU, sz size) uint32 {
				pc := c.reg.PC
				disp := int16(c.fetchPC())
				return c.readProgram(sz, uint32(int32(pc)+int32(disp)))
			}
		case 3:
			return func(c *CPU, sz size) uint32 {
				c.idle(2)
				pc := c.reg.PC
				ext := c.fetchPC()
				return c.readProgram(sz, c.calcIndex(pc, ext))
			}
		case 4:
			return func(c *CPU, sz size) uint32 {
				if sz == sizeLong {
					return c.fetchPCLong()
				}
				return uint32(c.fetchPC()) & sz.Mask()
			}
		}
	}
	return nil
}

// makeEAMemAddr returns a closure that computes a memory effective address.
// Valid for modes 2-7 (memory addressing modes). Side effects
// (postincrement/predecrement) are applied during address computation.
// Predecrement and the index modes take 2 internal clocks, as for a source
// operand.
func makeEAMemAddr(mode, reg uint16) eaAddrFunc {
	inner := makeEAAddr(mode, reg)
	switch {
	case mode == 4, mode == 6, mode == 7 && reg == 3:
		return func(c *CPU, sz size) uint32 {
			c.idle(2)
			return inner(c, sz)
		}
	}
	return inner
}

// makeEAAddr returns a closure that computes a memory effective address
// without internal clocks.
func makeEAAddr(mode, reg uint16) eaAddrFunc {
	switch mode {
	case 2:
		return func(c *CPU, _ size) uint32 { return c.reg.A[reg] }
	case 3:
		if reg == 7 {
			return func(c *CPU, sz size) uint32 {
				addr := c.reg.A[7]
				inc := uint32(sz)
				if sz == sizeByte {
					inc = 2
				}
				c.reg.A[7] += inc
				return addr
			}
		}
		return func(c *CPU, sz size) uint32 {
			addr := c.reg.A[reg]
			c.reg.A[reg] += uint32(sz)
			return addr
		}
	case 4:
		if reg == 7 {
			return func(c *CPU, sz size) uint32 {
				dec := uint32(sz)
				if sz == sizeByte {
					dec = 2
				}
				c.reg.A[7] -= dec
				return c.reg.A[7]
			}
		}
		return func(c *CPU, sz size) uint32 {
			c.reg.A[reg] -= uint32(sz)
			return c.reg.A[reg]
		}
	case 5:
		return func(c *CPU, _ size) uint32 {
			disp := int16(c.fetchPC())
			return uint32(int32(c.reg.A[reg]) + int32(disp))
		}
	case 6:
		return func(c *CPU, _ size) uint32 {
			ext := c.fetchPC()
			return c.calcIndex(c.reg.A[reg], ext)
		}
	case 7:
		switch reg {
		case 0:
			return func(c *CPU, _ size) uint32 {
				addr := int16(c.fetchPC())
				return uint32(int32(addr))
			}
		case 1:
			return func(c *CPU, _ size) uint32 { return c.fetchPCLong() }
		case 2:
			return func(c *CPU, _ size) uint32 {
				pc := c.reg.PC
				disp := int16(c.fetchPC())
				return uint32(int32(pc) + int32(disp))
			}
		case 3:
			return func(c *CPU, _ size) uint32 {
				pc := c.reg.PC
				ext := c.fetchPC()
				return c.calcIndex(pc, ext)
			}
		}
	}
	return nil
}

// calcIndex computes a base + d8(Xn) indexed address from an extension word.
// Extension word format: D/A | Reg(3) | W/L | 0(3) | Disp(8)
func (c *CPU) calcIndex(base uint32, ext uint16) uint32 {
	disp := int8(ext & 0xFF)
	xn := (ext >> 12) & 7

	var idx int32
	if ext&0x8000 != 0 {
		idx = int32(c.reg.A[xn])
	} else {
		idx = int32(c.reg.D[xn])
	}

	// Bit 11: 0 = sign-extend word index, 1 = full long index
	if ext&0x0800 == 0 {
		idx = int32(int16(idx))
	}

	return uint32(int32(base) + idx + int32(disp))
}
