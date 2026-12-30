package model

import "math"

// Every counter is the integral of its rate since boot. Reading a counter does
// not advance it, so several collectors observe the same synthetic device.
func (m *Model) trafficParameters(index int, out bool, scenario string) (base, amplitude, phase, period float64) {
	base = m.device.Traffic.Utilization
	variation := m.device.Traffic.Variation
	if scenario == "high-traffic" {
		base = .92
		variation = .06
	}
	if out {
		base *= .72
	}
	amplitude = math.Min(base*variation, 1-base)
	phase = m.phase + float64(index)*.61
	if out {
		phase += .37
	}
	period = 120
	if m.device.Traffic.Pattern == "diurnal" {
		period = 86400
	}
	return
}
func (m *Model) currentUtil(t float64, index int, out bool, scenario string) float64 {
	if !interfaceUp(scenario, index, t) {
		return 0
	}
	base, amplitude, phase, period := m.trafficParameters(index, out, scenario)
	switch m.device.Traffic.Pattern {
	case "sine", "diurnal":
		return clamp(base+amplitude*math.Sin(2*math.Pi*t/period+phase), 0, 1)
	case "burst":
		low, high := burstLevels(base, amplitude)
		shift := burstShift(phase)
		if math.Mod(t+shift, 60) < 10 {
			return high
		}
		return low
	default:
		return base
	}
}
func burstLevels(base, amplitude float64) (float64, float64) {
	return math.Max(0, base-amplitude*.75), math.Min(1, base+amplitude*2)
}
func burstShift(phase float64) float64 { return math.Mod(phase/(2*math.Pi)*60, 60) }
func (m *Model) primitive(t float64, index int, out bool, scenario string) float64 {
	if t <= 0 || scenario == "device-down" || (scenario == "link-down" && index == 1) {
		return 0
	}
	base, amplitude, phase, period := m.trafficParameters(index, out, scenario)
	gated := scenario == "flapping" && index == 1
	duration := t
	if gated {
		duration = periodicOnTime(t, 30, 15)
	}
	switch m.device.Traffic.Pattern {
	case "sine", "diurnal":
		w := 2 * math.Pi / period
		wave := (math.Cos(phase) - math.Cos(w*t+phase)) / w
		if gated {
			wave = gatedSineIntegral(t, w, phase, 30, 15)
		}
		return base*duration + amplitude*wave
	case "burst":
		low, high := burstLevels(base, amplitude)
		shift := burstShift(phase)
		on := periodicOnTime(t+shift, 60, 10) - periodicOnTime(shift, 60, 10)
		if gated {
			on = gatedBurstOnTime(t, shift)
		}
		return low*duration + (high-low)*on
	default:
		return base * duration
	}
}
func (m *Model) counter(t float64, index int, out bool, history []scenarioChange) uint64 {
	total := float64(0)
	for i, c := range history {
		if c.at >= t {
			break
		}
		end := t
		if i+1 < len(history) {
			end = math.Min(end, history[i+1].at)
		}
		if end > c.at {
			total += math.Max(0, m.primitive(end, index, out, c.name)-m.primitive(c.at, index, out, c.name))
		}
	}
	return wrapCounter(total * float64(m.device.SpeedMbps) * 1e6 / 8)
}
func wrapCounter(v float64) uint64 {
	if v <= 0 {
		return 0
	}
	return uint64(math.Mod(v, math.Exp2(64)))
}

func (m *Model) cpuBusyIntegral(t float64, history []scenarioChange) float64 {
	normalBase := m.device.CPUPercent / 100
	normalAmplitude := math.Min(.07, math.Min(normalBase, 1-normalBase))
	primitive := func(at float64, scenario string) float64 {
		base, amplitude, omega, phase := normalBase, normalAmplitude, 1.0/31, m.phase
		if scenario == "cpu-spike" {
			base, amplitude, omega, phase = .95, .03, 1.0/8, 0
		}
		return base*at + amplitude*(math.Cos(phase)-math.Cos(omega*at+phase))/omega
	}
	result := float64(0)
	for i, c := range history {
		if c.at >= t {
			break
		}
		end := t
		if i+1 < len(history) {
			end = math.Min(end, history[i+1].at)
		}
		if end > c.at {
			result += math.Max(0, primitive(end, c.name)-primitive(c.at, c.name))
		}
	}
	return clamp(result, 0, t)
}
func periodicOnTime(t, period, on float64) float64 {
	if t <= 0 {
		return 0
	}
	n := math.Floor(t / period)
	return n*on + math.Min(t-n*period, on)
}

func lastInterfaceChange(t float64, index int, history []scenarioChange) float64 {
	last := float64(0)
	for i, c := range history {
		if c.at > t {
			break
		}
		if i > 0 && interfaceUp(history[i-1].name, index, math.Max(0, math.Nextafter(c.at, 0))) != interfaceUp(c.name, index, c.at) {
			last = c.at
		}
		if c.name == "flapping" && index == 1 {
			end := t
			if i+1 < len(history) && history[i+1].at <= t {
				end = math.Nextafter(history[i+1].at, 0)
			}
			boundary := math.Floor(end/15) * 15
			if boundary >= c.at && boundary > last {
				last = boundary
			}
		}
	}
	return last
}

// Sum complete sine-wave windows analytically, avoiding work proportional to
// uptime when an interface has been flapping for weeks.
func gatedSineIntegral(t, w, phase, period, on float64) float64 {
	if t <= 0 {
		return 0
	}
	n := math.Floor(t / period)
	remainder := math.Min(t-n*period, on)
	step := w * period
	cosineSum := func(offset float64) float64 {
		if n == 0 {
			return 0
		}
		denom := math.Sin(step / 2)
		if math.Abs(denom) < 1e-12 {
			return n * math.Cos(offset)
		}
		return math.Sin(n*step/2) / denom * math.Cos(offset+(n-1)*step/2)
	}
	full := (cosineSum(phase) - cosineSum(phase+w*on)) / w
	tail := (math.Cos(w*n*period+phase) - math.Cos(w*(n*period+remainder)+phase)) / w
	return full + tail
}
func overlap(a, b, c, d float64) float64 { return math.Max(0, math.Min(b, d)-math.Max(a, c)) }
func gatedBurstOnTime(t, shift float64) float64 {
	if t <= 0 {
		return 0
	}
	n := math.Floor(t / 60)
	tail := t - n*60
	within := func(limit float64) float64 {
		result := float64(0)
		for _, gate := range []float64{0, 30} {
			for _, burst := range []float64{-shift, 60 - shift} {
				result += overlap(gate, math.Min(gate+15, limit), math.Max(0, burst), math.Min(limit, burst+10))
			}
		}
		return result
	}
	return n*within(60) + within(tail)
}
