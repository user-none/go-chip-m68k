package m68k

// checkInterrupt tests whether the pending interrupt should be serviced
// and processes it if so. Called at the start of each Step that has one
// pending (pendingIPL is not 0).
func (c *CPU) checkInterrupt() {
	mask := uint8((c.reg.SR >> 8) & 7)

	// Level 7 is non-maskable; all others must exceed the current mask
	if c.pendingIPL > mask || c.pendingIPL == 7 {
		c.processInterrupt()
	}
}

// processInterrupt services the pending interrupt: saves context, reads
// the vector, and jumps to the handler.
func (c *CPU) processInterrupt() {
	level := c.pendingIPL
	vec := c.pendingVec
	c.pendingIPL = 0
	c.pendingVec = nil
	c.stopped = false

	// Table 8-14 gives 44 clocks with the acknowledge cycle taking 4. No
	// source places the internal clocks: 6 before the acknowledge cycle
	// and 4 after it are not validated; the stacking and vector sequence
	// is that of the other exceptions.
	pushPC := c.reg.PC
	c.idle(6)
	c.fc = fcInterruptAck
	if c.ack != nil {
		c.ack.AcknowledgeInterrupt(level)
	}
	c.idle(busCycleClocks + 4)

	oldSR := c.enterSupervisor()
	c.reg.SR = (c.reg.SR & 0xF8FF) | uint16(level)<<8

	var vectorNum uint8
	if vec != nil {
		vectorNum = *vec
	} else {
		vectorNum = 24 + level // auto-vector
	}

	// A vector holding 0 is used as is: the spurious interrupt vector is
	// only taken when no device responds to the acknowledge (M68000 User's
	// Manual Sec 6.3.4).
	c.stackException(int(vectorNum), pushPC, oldSR)
}
