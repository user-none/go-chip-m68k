# m68k

A clean-room Motorola 68000 (MC68000) CPU emulator written in Go.

## Overview

This package implements a cycle-approximate, instruction-accurate emulation of
the MC68000 processor. The MC68000 is a 32-bit internal / 16-bit external CISC
processor featuring:

- Eight 32-bit data registers (D0-D7)
- Eight 32-bit address registers (A0-A7), where A7 is the stack pointer
- A 32-bit program counter (24-bit external address bus)
- A 16-bit status register (system byte + condition code register)
- Dual stack pointers (USP for user mode, SSP for supervisor mode)

The full MC68000 instruction set is implemented.

## Usage

The CPU communicates with the outside world through the `Bus` interface. Callers
provide a `Bus` implementation that maps reads and writes to memory, I/O, or
other hardware.

```go
package main

import "github.com/user-none/go-chip-m68k"

type MyBus struct {
    rom [512 * 1024]byte
    ram [64 * 1024]byte
}

func (b *MyBus) Read8(addr uint32) uint8    { /* ... */ }
func (b *MyBus) Read16(addr uint32) uint16  { /* ... */ }
func (b *MyBus) Read32(addr uint32) uint32  { /* ... */ }
func (b *MyBus) Write8(addr uint32, val uint8)   { /* ... */ }
func (b *MyBus) Write16(addr uint32, val uint16) { /* ... */ }
func (b *MyBus) Write32(addr uint32, val uint32) { /* ... */ }
func (b *MyBus) Reset() {}

func main() {
    bus := &MyBus{}
    // Load ROM data into bus.rom ...

    cpu := m68k.New(bus)

    for !cpu.Halted() {
        cycles := cpu.Step()
        // Use cycles for timing synchronization
    }
}
```

## Bus Interface

```go
type Bus interface {
    Read8(addr uint32) uint8
    Read16(addr uint32) uint16
    Read32(addr uint32) uint32
    Write8(addr uint32, val uint8)
    Write16(addr uint32, val uint16)
    Write32(addr uint32, val uint32)
    Reset()
}
```

All addresses passed to `Bus` methods are masked to 24 bits by the CPU.
The CPU makes one call per bus cycle: `Read8`/`Write8` for a byte and
`Read16`/`Write16` for a word. A long operand is two word bus cycles (high
word first, except predecrement writes, which write the low word first), so
`Read32`/`Write32` are not called by the CPU. Word and long accesses to odd
addresses are detected by the CPU and cause an address error without
reaching the bus.

`Reset()` is called when the CPU executes a RESET instruction, allowing the bus
to reset connected peripherals.

## API

### CPU Lifecycle

| Function | Description |
|---|---|
| `New(bus Bus) *CPU` | Create a CPU and perform a hardware reset |
| `Reset()` | Hardware reset: load SSP from 0x0, PC from 0x4, enter supervisor mode |
| `Step() int` | Execute one instruction, return cycles consumed |
| `StepCycles(budget int) int` | Execute one instruction within a cycle budget |
| `Halted() bool` | True if the CPU is halted (double fault) |
| `Stopped() bool` | True while stopped by STOP, until an interrupt is taken |
| `Cycles() uint64` | Total cycle count since last reset |

### State Access

| Function | Description |
|---|---|
| `Registers() Registers` | Snapshot of all programmer-visible registers |
| `IR() uint16` | First word of the executing instruction, without a register copy |
| `PC() uint32` | Program counter, without a register copy |
| `SetState(regs Registers)` | Set all registers directly (for testing) |

### Save States

| Function | Description |
|---|---|
| `Serialize() []byte` | Return the CPU state as a new blob |
| `Deserialize(buf []byte) error` | Restore the CPU state from a blob |
| `ValidateState(buf []byte) error` | Check a blob without a CPU; changes nothing |
| `SerializeSize` | Largest blob `Serialize` writes, for size estimates |

Save at an instruction boundary (between `Step` calls). The bus is not part
of the state.

A blob is a version byte followed by tagged field records, big-endian:

    blob:  version u8 | field records
    field: nameLen u8 | name | size u32 | data[size]

Records may appear in any order. The fields are `d0`-`d7`, `a0`-`a7`, `pc`,
`sr`, `usp`, `ssp`, `ir`, `irq` and `irc` (prefetch queue), `cycles`,
`stopped`, `halted`, `pendingIPL`, `pendingVec` and `deficit`. All are
required except `pendingVec`, which is present only when a pending interrupt
carries a vector. The blob length varies, up to `SerializeSize`.

`Deserialize` and `ValidateState` reject a blob whose version is newer than
the one written or older than the oldest supported, a truncated record, an
unknown, repeated or missing field, a field of the wrong size, and an out of
range value (undefined `sr` bits, `stopped` or `halted` other than 0 or 1,
`pendingIPL` above 7, a negative `deficit`). `Deserialize` checks the whole
blob before changing anything, so on an error the CPU is unchanged.

Version 2 is the tagged format and the oldest accepted. Version 1, the
earlier fixed layout, is rejected: it has no prefetch queue, and the queue
cannot be rebuilt without memory.

### Interrupts

| Function | Description |
|---|---|
| `RequestInterrupt(level uint8, vector *uint8)` | Queue an interrupt at the given priority level (1-7) |

Pass `nil` for `vector` to use auto-vectoring. A higher priority level replaces
a pending lower-level interrupt. Level 7 is non-maskable.

### Disassembly

| Function | Description |
|---|---|
| `Disassemble(pc uint32, fetch func(addr uint32) uint16) (string, uint32)` | Decode the instruction at `pc`, return its text and length in bytes |

Instruction words are read through `fetch`, so no CPU or `Bus` is needed. The
text is in Motorola syntax, with branch targets and PC-relative operands
resolved to absolute addresses. Opcodes the CPU treats as illegal decode as
`DC.W $XXXX` with length 2, except `$4AFC`, which decodes as `ILLEGAL`.

### Types

```go
type Registers struct {
    D   [8]uint32  // Data registers
    A   [8]uint32  // Address registers (A7 is active stack pointer)
    PC  uint32     // Program counter
    SR  uint16     // Status register
    USP uint32     // User stack pointer (shadowed)
    SSP uint32     // Supervisor stack pointer (shadowed)
    IR  uint16     // Instruction register
}
```

## m68kdisasm

A command line disassembler for flat binary files, built on `Disassemble`. It
prints one line per instruction: address, raw instruction words, text. An
instruction truncated by the end of the file is printed as `DC.W` lines, one
per remaining word.

| Flag | Default | Meaning |
|---|---|---|
| `-file` | (required) | Path to the binary to disassemble |
| `-base` | `0` | Hex base address the file is mapped at; the base plus the file size must stay within the 24-bit address space |
| `-addr` | (required unless `-all`) | Hex start address (`$`, `0x`, or bare hex) |
| `-count` | `20` | Number of instructions to disassemble |
| `-all` | false | Disassemble from `-addr` (default `-base`) to the end of the file |

The file length must be even, since instructions are word-aligned.

```
# 30 instructions starting at 0x1000
go run ./cmd/m68kdisasm -file program.bin -addr 0x1000 -count 30

# Whole file
go run ./cmd/m68kdisasm -file program.bin -all
```

## Instruction Set

The complete MC68000 instruction set is organized into the following groups:

| Category | Instructions |
|---|---|
| Data Movement | MOVE, MOVEA, MOVEQ, MOVEP, MOVEM, LEA, PEA, EXG, SWAP |
| Arithmetic | ADD, ADDA, ADDI, ADDQ, ADDX, SUB, SUBA, SUBI, SUBQ, SUBX, CMP, CMPA, CMPI, CMPM, MULU, MULS, DIVU, DIVS, NEG, NEGX, CLR, EXT, CHK |
| Logical | AND, ANDI, OR, ORI, EOR, EORI, NOT, TST, TAS |
| Shift/Rotate | ASL, ASR, LSL, LSR, ROL, ROR, ROXL, ROXR |
| Bit Manipulation | BTST, BCHG, BCLR, BSET |
| Branch/Jump | Bcc, BRA, BSR, DBcc, JMP, JSR, RTS, RTE, RTR, Scc |
| BCD Arithmetic | ABCD, SBCD, NBCD |
| System Control | NOP, STOP, RESET, TRAP, TRAPV, LINK, UNLK, MOVE to/from SR, MOVE to/from CCR, MOVE USP, ANDI/ORI/EORI to CCR, ANDI/ORI/EORI to SR |

All 12 MC68000 addressing modes are supported:

| Mode | Syntax | Description |
|---|---|---|
| 0 | Dn | Data register direct |
| 1 | An | Address register direct |
| 2 | (An) | Address register indirect |
| 3 | (An)+ | Post-increment |
| 4 | -(An) | Pre-decrement |
| 5 | d16(An) | Displacement |
| 6 | d8(An,Xn) | Indexed |
| 7.0 | abs.W | Absolute short |
| 7.1 | abs.L | Absolute long |
| 7.2 | d16(PC) | PC-relative displacement |
| 7.3 | d8(PC,Xn) | PC-relative indexed |
| 7.4 | #imm | Immediate |

## Exceptions and Interrupts

The CPU supports the standard MC68000 exception model:

- **Reset** (vectors 0-1): SSP and PC initialization
- **Bus/Address Error** (vectors 2-3): Invalid memory access
- **Illegal Instruction** (vector 4): Unrecognized opcode
- **Divide by Zero** (vector 5): Division with zero divisor
- **CHK** (vector 6): Register out of bounds
- **TRAPV** (vector 7): Overflow trap
- **Privilege Violation** (vector 8): Supervisor instruction in user mode
- **Line-A / Line-F** (vectors 10-11): Unimplemented opcode lines
- **Auto-vectors** (vectors 25-31): Hardware interrupt levels 1-7
- **TRAP #0-#15** (vectors 32-47): Software traps

Interrupts are checked at the start of each `Step()` call. The interrupt mask
in the status register (bits 10-8) controls which levels are serviced. Level 7
is non-maskable.

## Design Notes

- **Bus cycle level**: each instruction runs as its sequence of bus cycles
  and internal clocks in hardware order. A bus cycle is charged when it is
  made, so `Cycles()` read from a bus callback is the clock that access
  starts at. The two-word prefetch queue is modeled. Instruction totals
  follow the Motorola manuals; where a manual gives only a maximum or a
  different time, the items below give the timing used.
- **Bit manipulation** on a data register takes 2 clocks less for a bit number
  below 16, for the static (`#imm,Dn`) forms as well as the dynamic ones
  (Table 8-8 gives the maximums). `BTST Dn,#imm` takes 10 clocks (Table 8-8
  gives 8).
- **Multiply** timing is 38 + 2n clocks plus the EA time (MC68000 User's
  Manual Table 8-4): n is the number of 1 bits in the source for MULU, and the
  number of 10 or 01 bit pairs in the source with a 0 appended below its LSB
  for MULS.
- **Divide** timing depends on the operands. The manual gives only the
  maximum. The timing is that of a restoring division whose steps each cost
  less when a quotient bit is set, with separate costs for overflow and for
  the operand signs (DIVS). See `divuCycles` and `divsCycles`.
- **CHK and divide by zero** exceptions take their own times plus the EA time
  (MC68000 User's Manual Table 8-14): divide by zero 38 clocks; a CHK trap 38,
  or 40 for a negative value not above the bound where bound - value fits in a
  signed word (the manual gives 40 for all). Without a trap CHK clears N, Z,
  V and C, which the manual leaves undefined.
- **Vectors** are used as read, including 0: an exception or interrupt through
  a vector holding 0 jumps to address 0. The uninitialized interrupt vector
  (15) and the spurious interrupt vector (24) are only taken when a device
  supplies vector 15 or no device responds to the acknowledge (MC68000 User's
  Manual Sec 6.3.3, 6.3.4); with `SetIPL` the device always responds.
- **Opcode dispatch** uses a 64K-entry lookup table indexed by the first
  instruction word for constant-time decode.
- **Address errors** on word/long access to odd addresses, including a jump
  to an odd address, abort the instruction at the faulting access and take
  the address error exception with the 14-byte frame (MC68000 User's Manual
  Sec 6.3.10). The stacked PC, SR, IR and register side effects are those at
  the fault. An address error while stacking an address error halts the CPU
  (double fault).
- **Interrupts** take 44 clocks (Table 8-14). The placement of the internal
  clocks around the acknowledge cycle is not validated.
- **Trace exception** (T flag) is not implemented.
- **Data registers** are `uint32` internally for cleaner bit manipulation.
- **No external dependencies** beyond the Go standard library.

## Testing

The test suite contains ~2,000 hand-picked tests built from the MC68000
reference corpus at
[SingleStepTests/m68000](https://github.com/SingleStepTests/m68000). The
corpus is generated from a microcode-level model of the 68000, not measured
on hardware, and is checked as correct except for TAS and TRAPV. Coverage
spans all 127 instructions with 14 test cases each (5 hand-picked + 9
algorithmically selected from the JSON corpus), validating register results,
memory writes, flag calculations, cycle counts, and addressing mode behavior.

```
go test ./...
```

### Full SST Suite

An optional JSON test runner can execute the complete SingleStepTests corpus
(~127 files, 2,500 tests each, ~300K+ total) directly from the JSON files:

```
go test -v -run TestSSTRunner -sstpath ~/path/to/m68000/v1
```

Run a single instruction file:

```
go test -v -run TestSSTRunner/ABCD.json -sstpath ~/path/to/m68000/v1
```

Include the skipped files (TAS, TRAPV):

```
go test -v -run TestSSTRunner -sstpath ~/path/to/m68000/v1 -sststrict
```

The runner skips TAS and TRAPV: the corpus is known not to be fully correct
for these instructions.

Each test compares the final registers, RAM and prefetch queue, the total
cycle count, and every bus cycle in order (start clock, read or write,
function code, address, size, data). Address error cases are run like any
other test. All tests in the non-skipped files pass.
