package platform

import (
	"encoding/binary"
	"math"
)

// PlayAlertSound 播放内置的消息提示音（低沉的两次短促音）。
//
// 尽力而为：没有音频设备、播放器不可用时静默返回，不阻塞调用方。
// 提示音由代码合成，不引入二进制资源与解码依赖。
func PlayAlertSound() { playAlertSound() }

// alertWav 合成一段 16-bit / 16kHz 单声道 WAV。
//
// 两次低频短促衰减音（约 190Hz、160Hz）叠加少量噪声，听感接近低沉的「咳咳」；
// 总时长约 0.45s，音量压低，避免突兀。
func alertWav() []byte {
	const (
		rate       = 16000
		totalMs    = 460
		peakVolume = 0.32
	)
	total := rate * totalMs / 1000
	samples := make([]int16, total)

	type burst struct {
		startMs int
		durMs   int
		freq    float64
		weight  float64
	}
	bursts := []burst{
		{startMs: 0, durMs: 110, freq: 190, weight: 1.0},
		{startMs: 150, durMs: 120, freq: 160, weight: 0.85},
	}

	// 固定种子的简单 LCG：结果可复现，避免全局随机源。
	seed := uint32(0x9E3779B9)
	noise := func() float64 {
		seed = seed*1664525 + 1013904223
		return float64(int32(seed>>8))/float64(1<<23) - 1
	}

	for i := range samples {
		t := float64(i) / rate
		var value float64
		for _, b := range bursts {
			start := float64(b.startMs) / 1000
			dur := float64(b.durMs) / 1000
			if t < start || t >= start+dur {
				continue
			}
			local := (t - start) / dur
			envelope := math.Exp(-4.5*local) * (1 - local)
			tone := math.Sin(2 * math.Pi * b.freq * (t - start))
			value += (0.65*tone + 0.35*noise()) * envelope * b.weight
		}
		if value > 1 {
			value = 1
		} else if value < -1 {
			value = -1
		}
		samples[i] = int16(value * peakVolume * 32767)
	}
	return encodeWAV(samples, rate)
}

// encodeWAV 把 16-bit 单声道采样包成标准 RIFF/WAVE。
func encodeWAV(samples []int16, rate int) []byte {
	dataSize := len(samples) * 2
	buf := make([]byte, 44+dataSize)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(36+dataSize))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(buf[22:24], 1) // mono
	binary.LittleEndian.PutUint32(buf[24:28], uint32(rate))
	binary.LittleEndian.PutUint32(buf[28:32], uint32(rate*2)) // byte rate
	binary.LittleEndian.PutUint16(buf[32:34], 2)              // block align
	binary.LittleEndian.PutUint16(buf[34:36], 16)             // bits per sample
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], uint32(dataSize))
	for i, sample := range samples {
		binary.LittleEndian.PutUint16(buf[44+i*2:], uint16(sample))
	}
	return buf
}
