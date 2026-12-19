package m68k

func init() {
	registerNOP()
	registerSTOP()
	registerRESET()
	registerTRAP()
	registerTRAPV()
	registerLINK()
	registerUNLK()
	registerMoveToFromSR()
	registerAndiOriEoriSRCCR()
}

// --- NOP ---

func registerNOP() {
	opcodeTable[0x4E71] = opNOP
}

// opNOP: the final prefetch only (`p`).
func opNOP(c *CPU) {}

// --- STOP ---

func registerSTOP() {
	opcodeTable[0x4E72] = opSTOP
}

func opSTOP(c *CPU) {
	if !c.supervisor() {
		c.exception(vecPrivilegeViolation)
		return
	}

	// The SR is loaded from irc, then 4 internal clocks with no bus cycle;
	// the queue is not refilled.
	c.setSR(c.irc)
	c.idle(4)
	c.stopped = true
	c.npDone = true
}

// --- RESET ---

func registerRESET() {
	opcodeTable[0x4E70] = opRESET
}

func opRESET(c *CPU) {
	if !c.supervisor() {
		c.exception(vecPrivilegeViolation)
		return
	}

	// `128K p` (Table 8-12 132 total). When the reset line is asserted
	// within the 128 clocks is not verified.
	c.bus.Reset()
	c.idle(128)
}

// --- TRAP ---

func registerTRAP() {
	// Encoding: 0100 1110 0100 VVVV (vector 0-15 -> exception vectors 32-47)
	for v := uint16(0); v < 16; v++ {
		opcode := 0x4E40 | v
		opcodeTable[opcode] = opTRAP
	}
}

func opTRAP(c *CPU) {
	vector := int(c.ir&0xF) + vecTrap0
	c.exception(vector)
}

// --- TRAPV ---

func registerTRAPV() {
	opcodeTable[0x4E76] = opTRAPV
}

func opTRAPV(c *CPU) {
	// No trap: the final prefetch only.
	if c.reg.SR&flagV != 0 {
		c.exception(vecTRAPV)
	}
}

// --- LINK ---

func registerLINK() {
	// Encoding: 0100 1110 0101 0AAA
	for an := uint16(0); an < 8; an++ {
		opcodeTable[0x4E50|an] = opLINK
	}
}

// opLINK: `p w w p`: the displacement word, then An (A7 before the
// decrement for LINK A7) pushed high word first.
func opLINK(c *CPU) {
	an := c.ir & 7
	disp := int16(c.fetchPC())

	v := c.reg.A[an]
	c.reg.A[7] -= 4
	c.writeBus(sizeLong, c.reg.A[7], v)
	c.reg.A[an] = c.reg.A[7]
	c.reg.A[7] = uint32(int32(c.reg.A[7]) + int32(disp))
}

// --- UNLK ---

func registerUNLK() {
	// Encoding: 0100 1110 0101 1AAA
	for an := uint16(0); an < 8; an++ {
		opcodeTable[0x4E58|an] = opUNLK
	}
}

// opUNLK: `r r p`. The long is read at An before A7 changes: an address
// error stacks the prefetch address and leaves A7 and An unchanged.
func opUNLK(c *CPU) {
	an := c.ir & 7
	c.faultPC = c.au
	v := c.readBus(sizeLong, c.reg.A[an])
	c.reg.A[7] = c.reg.A[an] + 4
	c.reg.A[an] = v
}

// --- MOVE to/from SR, MOVE to/from CCR ---

func registerMoveToFromSR() {
	// MOVE SR,<ea> (read SR - privileged on 010+, unprivileged on 000)
	// Encoding: 0100 0000 11ss ssss
	for mode := uint16(0); mode < 8; mode++ {
		if mode == 1 {
			continue
		}
		for reg := uint16(0); reg < 8; reg++ {
			if mode == 7 && reg > 1 {
				continue
			}
			opcodeTable[0x40C0|mode<<3|reg] = makeMOVEfromSR(mode, reg)
		}
	}

	// MOVE <ea>,CCR
	// Encoding: 0100 0100 11ss ssss
	for mode := uint16(0); mode < 8; mode++ {
		if mode == 1 {
			continue
		}
		for reg := uint16(0); reg < 8; reg++ {
			if mode == 7 && reg > 4 {
				continue
			}
			opcodeTable[0x44C0|mode<<3|reg] = makeMOVEtoCCR(mode, reg)
		}
	}

	// MOVE <ea>,SR (privileged)
	// Encoding: 0100 0110 11ss ssss
	for mode := uint16(0); mode < 8; mode++ {
		if mode == 1 {
			continue
		}
		for reg := uint16(0); reg < 8; reg++ {
			if mode == 7 && reg > 4 {
				continue
			}
			opcodeTable[0x46C0|mode<<3|reg] = makeMOVEtoSR(mode, reg)
		}
	}

	// MOVE USP,An and MOVE An,USP (privileged)
	// Encoding: 0100 1110 0110 DAAA (D=0: An->USP, D=1: USP->An)
	for an := uint16(0); an < 8; an++ {
		opcodeTable[0x4E60|an] = opMOVEtoUSP
		opcodeTable[0x4E68|an] = opMOVEfromUSP
	}
}

// makeMOVEfromSR: Dn `p 2K`; memory reads the operand before writing it:
// RMW pattern `<ea read> p w`.
func makeMOVEfromSR(mode, reg uint16) opFunc {
	if mode == 0 {
		return func(c *CPU) {
			c.reg.D[reg] = (c.reg.D[reg] & 0xFFFF0000) | uint32(c.reg.SR)
			c.finishIdle(2)
		}
	}
	rmw := makeEARMW(mode, reg)
	return func(c *CPU) {
		a, _ := rmw(c, sizeWord)
		c.writeBackRMW(sizeWord, a, uint32(c.reg.SR))
	}
}

// reloadQueue ends an instruction that changes the SR: 4 internal clocks,
// then the queue is read again from the next instruction (`4K p p`), in
// the mode of the new SR.
func (c *CPU) reloadQueue() {
	c.idle(4)
	c.jump(c.reg.PC)
}

// makeMOVEtoCCR: `<ea read> 4K p p`.
func makeMOVEtoCCR(mode, reg uint16) opFunc {
	read := makeEARead(mode, reg)
	return func(c *CPU) {
		val := read(c, sizeWord)
		c.setCCR(uint8(val))
		c.reloadQueue()
	}
}

// makeMOVEtoSR: `<ea read> 4K p p`.
func makeMOVEtoSR(mode, reg uint16) opFunc {
	read := makeEARead(mode, reg)
	return func(c *CPU) {
		if !c.supervisor() {
			c.exception(vecPrivilegeViolation)
			return
		}
		val := read(c, sizeWord)
		c.setSR(uint16(val))
		c.reloadQueue()
	}
}

// opMOVEtoUSP: the final prefetch only (`p`).
func opMOVEtoUSP(c *CPU) {
	if !c.supervisor() {
		c.exception(vecPrivilegeViolation)
		return
	}
	an := c.ir & 7
	c.reg.USP = c.reg.A[an]
}

// opMOVEfromUSP: the final prefetch only (`p`).
func opMOVEfromUSP(c *CPU) {
	if !c.supervisor() {
		c.exception(vecPrivilegeViolation)
		return
	}
	an := c.ir & 7
	c.reg.A[an] = c.reg.USP
}

// --- ANDI/ORI/EORI to CCR and SR ---

func registerAndiOriEoriSRCCR() {
	// ANDI to CCR: 0000 0010 0011 1100
	opcodeTable[0x023C] = opANDItoCCR
	// ANDI to SR:  0000 0010 0111 1100
	opcodeTable[0x027C] = opANDItoSR
	// ORI to CCR:  0000 0000 0011 1100
	opcodeTable[0x003C] = opORItoCCR
	// ORI to SR:   0000 0000 0111 1100
	opcodeTable[0x007C] = opORItoSR
	// EORI to CCR: 0000 1010 0011 1100
	opcodeTable[0x0A3C] = opEORItoCCR
	// EORI to SR:  0000 1010 0111 1100
	opcodeTable[0x0A7C] = opEORItoSR
}

// ANDI, ORI and EORI to CCR and SR: the immediate word, 8 internal clocks,
// then the queue read again (`p 8K p p`).

func opANDItoCCR(c *CPU) {
	imm := c.fetchPC()
	c.setCCR(uint8(c.reg.SR) & uint8(imm))
	c.idle(4)
	c.reloadQueue()
}

func opANDItoSR(c *CPU) {
	if !c.supervisor() {
		c.exception(vecPrivilegeViolation)
		return
	}
	imm := c.fetchPC()
	c.setSR(c.reg.SR & imm)
	c.idle(4)
	c.reloadQueue()
}

func opORItoCCR(c *CPU) {
	imm := c.fetchPC()
	c.setCCR(uint8(c.reg.SR) | uint8(imm))
	c.idle(4)
	c.reloadQueue()
}

func opORItoSR(c *CPU) {
	if !c.supervisor() {
		c.exception(vecPrivilegeViolation)
		return
	}
	imm := c.fetchPC()
	c.setSR(c.reg.SR | imm)
	c.idle(4)
	c.reloadQueue()
}

func opEORItoCCR(c *CPU) {
	imm := c.fetchPC()
	c.setCCR(uint8(c.reg.SR) ^ uint8(imm))
	c.idle(4)
	c.reloadQueue()
}

func opEORItoSR(c *CPU) {
	if !c.supervisor() {
		c.exception(vecPrivilegeViolation)
		return
	}
	imm := c.fetchPC()
	c.setSR(c.reg.SR ^ imm)
	c.idle(4)
	c.reloadQueue()
}
