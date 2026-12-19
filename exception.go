package m68k

// MC68000 exception vector numbers.
const (
	vecAddressError       = 3
	vecIllegalInstruction = 4
	vecDivideByZero       = 5
	vecCHK                = 6
	vecTRAPV              = 7
	vecPrivilegeViolation = 8
	vecLineA              = 10
	vecLineF              = 11
	vecTrap0              = 32 // TRAP #0 through TRAP #15 = vectors 32-47
)

// exception processes a group 1 or 2 exception: four internal clocks,
// enter supervisor mode, stack the PC and SR, read the vector and start
// the handler. The stacking writes are the PC low word, the SR, then the
// PC high word.
func (c *CPU) exception(vector int) {
	// Group 1 faults (illegal instruction, privilege violation, Line-A,
	// Line-F) stack the address of the faulting instruction; group 2
	// exceptions (TRAP, TRAPV, CHK, divide by zero) stack the address of
	// the next instruction.
	pushPC := c.reg.PC
	switch vector {
	case vecIllegalInstruction, vecPrivilegeViolation, vecLineA, vecLineF:
		pushPC = c.prevPC
	}
	c.idle(4)
	oldSR := c.enterSupervisor()
	c.stackException(vector, pushPC, oldSR)
}

// enterSupervisor switches to supervisor mode with trace clear and returns
// the SR from before.
func (c *CPU) enterSupervisor() uint16 {
	oldSR := c.reg.SR
	if c.reg.SR&flagS == 0 {
		c.reg.USP = c.reg.A[7]
		c.reg.A[7] = c.reg.SSP
	}
	c.reg.SR = (c.reg.SR | flagS) &^ flagT
	return oldSR
}

// stackException stacks the PC and the given SR and jumps through the
// vector. A vector holding 0 is used as is: the CPU does not test the
// contents (M68000 User's Manual Sec 6.3.3).
func (c *CPU) stackException(vector int, pushPC uint32, oldSR uint16) {
	sp := c.reg.A[7] - 6
	c.reg.A[7] = sp
	fc := fcSuperData
	c.write16(sp+4, uint16(pushPC), fc)
	c.write16(sp, oldSR, fc)
	c.write16(sp+2, uint16(pushPC>>16), fc)
	c.vectorJump(vector)
	c.npDone = true
}
