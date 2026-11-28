package ble

import (
	"testing"
	"time"
)

func TestChihirosMsgSeqSkipsReservedByte(t *testing.T) {
	seq := ChihirosMsgSeq{hi: 0, lo: 0x59}
	got := seq.Next()
	if got != [2]byte{0, 0x5B} {
		t.Fatalf("expected (0, 0x5B) skipping 0x5A, got %#v", got)
	}
	seq = ChihirosMsgSeq{hi: 0x59, lo: 0xFF}
	got = seq.Next()
	if got != [2]byte{0x5B, 0x00} {
		t.Fatalf("expected (0x5B, 0x00) skipping hi=0x5A, got %#v", got)
	}
}

func TestChihirosCommandEncodingAndChecksum(t *testing.T) {
	// Auth: cmd=90(0x5A), 1, len=6, msg=(0,1), mode=4, param=1, checksum=1^6^0^1^4^1 = 3
	auth := ChihirosAuthCommand([2]byte{0, 1})
	want := []byte{0x5A, 0x01, 0x06, 0x00, 0x01, 0x04, 0x01, 0x03}
	if len(auth) != len(want) {
		t.Fatalf("auth len=%d want=%d (%x)", len(auth), len(want), auth)
	}
	for i := range want {
		if auth[i] != want[i] {
			t.Fatalf("auth[%d]=0x%02X want 0x%02X (full=%x)", i, auth[i], want[i], auth)
		}
	}

	// Brightness: cmd=90, 1, len=7, msg=(0,2), mode=7, ch=0, lvl=80, cs=1^7^0^2^7^0^80 = 83
	bright := ChihirosSetBrightnessCommand([2]byte{0, 2}, 0, 80)
	if bright[len(bright)-1] != ChihirosChecksum(bright[:len(bright)-1]) {
		t.Fatalf("checksum mismatch on brightness frame: %x", bright)
	}
	if bright[5] != 7 || bright[6] != 0 || bright[7] != 80 {
		t.Fatalf("unexpected brightness payload: %x", bright)
	}
}

func TestChihirosBatches(t *testing.T) {
	now := time.Date(2026, 11, 28, 22, 0, 5, 0, time.Local)
	manual := BuildChihirosManualBatch(now, 1, []int{65})
	if len(manual) != 4 {
		t.Fatalf("expected 4 frames in manual batch, got %d", len(manual))
	}
	if manual[2][5] != 5 || manual[2][6] != 11 {
		t.Fatalf("expected switch to manual frame, got %x", manual[2])
	}
	if manual[3][5] != 7 || manual[3][6] != 0 || manual[3][7] != 65 {
		t.Fatalf("expected channel 0 = 65%%, got %x", manual[3])
	}

	sched := BuildChihirosScheduleBatch(now, 9, 0, 19, 0, 30, 0x7F, 1, []int{85})
	if len(sched) != 5 {
		t.Fatalf("expected 5 frames in schedule batch, got %d", len(sched))
	}
	add := sched[4]
	if add[0] != 165 || add[5] != 25 || len(add) != 21 {
		t.Fatalf("unexpected add_auto_setting frame: len=%d bytes=%x", len(add), add)
	}
	if add[6] != 9 || add[7] != 0 || add[8] != 19 || add[9] != 0 || add[10] != 30 || add[11] != 0x7F || add[12] != 85 || add[13] != 255 {
		t.Fatalf("unexpected add_auto_setting params: %x", add)
	}
}
