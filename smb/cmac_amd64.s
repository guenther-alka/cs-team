//go:build amd64 && !purego

#include "textflag.h"

// func cbcMacAsm(rk *[176]byte, x *[16]byte, p *byte, blocks int)
TEXT ·cbcMacAsm(SB), NOSPLIT, $0-32
	MOVQ  rk+0(FP), AX
	MOVQ  x+8(FP), BX
	MOVQ  p+16(FP), SI
	MOVQ  blocks+24(FP), CX
	MOVOU (BX), X0
	MOVOU 0(AX), X1
	MOVOU 16(AX), X2
	MOVOU 32(AX), X3
	MOVOU 48(AX), X4
	MOVOU 64(AX), X5
	MOVOU 80(AX), X6
	MOVOU 96(AX), X7
	MOVOU 112(AX), X8
	MOVOU 128(AX), X9
	MOVOU 144(AX), X10
	MOVOU 160(AX), X11
	TESTQ CX, CX
	JZ    done

loop:
	MOVOU      (SI), X12
	PXOR       X12, X0
	PXOR       X1, X0
	AESENC     X2, X0
	AESENC     X3, X0
	AESENC     X4, X0
	AESENC     X5, X0
	AESENC     X6, X0
	AESENC     X7, X0
	AESENC     X8, X0
	AESENC     X9, X0
	AESENC     X10, X0
	AESENCLAST X11, X0
	ADDQ       $16, SI
	DECQ       CX
	JNZ        loop

done:
	MOVOU X0, (BX)
	RET
