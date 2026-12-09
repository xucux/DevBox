package platform

import (
	"encoding/binary"
	"testing"
)

func TestAlertWavHeaderAndWaveform(t *testing.T) {
	wav := alertWav()
	if len(wav) <= 44 {
		t.Fatalf("wav too short: %d", len(wav))
	}
	if string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" || string(wav[12:16]) != "fmt " {
		t.Fatalf("bad RIFF header: %q %q %q", wav[0:4], wav[8:12], wav[12:16])
	}
	if got := binary.LittleEndian.Uint32(wav[24:28]); got != 16000 {
		t.Fatalf("sample rate = %d, want 16000", got)
	}
	if got := binary.LittleEndian.Uint16(wav[22:24]); got != 1 {
		t.Fatalf("channels = %d, want mono", got)
	}
	if got := binary.LittleEndian.Uint16(wav[34:36]); got != 16 {
		t.Fatalf("bits = %d, want 16", got)
	}
	dataSize := int(binary.LittleEndian.Uint32(wav[40:44]))
	if dataSize+44 != len(wav) {
		t.Fatalf("data size = %d, file = %d", dataSize, len(wav))
	}

	silent := true
	for _, b := range wav[44:] {
		if b != 0 {
			silent = false
			break
		}
	}
	if silent {
		t.Fatal("waveform is silent")
	}
}
