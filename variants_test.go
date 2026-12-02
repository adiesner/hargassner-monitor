package main

import (
	"math"
	"strings"
	"testing"

	"github.com/creativeprojects/go-homie"
)

// Real records. Token 0 is "pm"; token 1 is the first value after "pm".
const (
	// 96-token record from logfile.txt (2026-12-01, Gluterhaltung).
	hsv15Record2026 = "pm 10 0.0 53 65 4.0 3.8 40.9 140.0 41.4 0.0 47 125 0 51 100.0 100.0 0 0.0 0.0 0.0 0 8.5 0 70 25 140 140 140.0 140.0 0.0 0.0 100.0 100.0 140 140 140.0 140.0 0.0 0.0 100.0 100.0 140 0.00 0.00 0.0 0.00 0.00 0.00 140.00 0 0 0 206 148 91 143 39 179 31 207 1 6 200 1 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 39957 4262 -16000 0 0 10 90 0 c9 ffff 900 900 0"
	// 94-token record from raw_ttyUSB0.txt (2017-11-26, Gluterhaltung).
	hsv15Record2017Idle = "pm 10 0.7 76 110 2.9 3.5 30.7 140.0 30.0 0.0 57 125 0 72 100.0 100.0 0 0.0 0.0 0.0 0 9.5 0 65 40 140 140 140.0 140.0 0.0 0.0 100.0 100.0 140 140 140.0 140.0 0.0 0.0 100.0 100.0 140 0.00 0.00 0.0 0.00 0.00 0.00 140.00 0 0 0 0 10 0 0 1 7 0 0 1 6 200 3 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 56426 6018 2880 10 90 0 cb 2222 900 900 0"
	// 94-token ignition record from raw_ttyUSB0_withText.txt with a running
	// feed screw (token 17 = 78 mA).
	hsv15Record2017Ignition = "pm 6 18.3 70 79 3.8 4.1 30.8 140.0 30.0 0.0 55 125 60 72 100.0 100.0 78 0.0 0.0 0.0 80 9.5 70 65 40 140 140 140.0 140.0 0.0 0.0 100.0 100.0 140 140 140.0 140.0 0.0 0.0 100.0 100.0 140 0.00 0.00 0.0 0.00 0.00 0.00 140.00 0 24 396 0 10 0 0 1 7 0 0 1 6 200 3 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 56426 6018 2880 10 90 40 db 2222 900 900 0"
	// 94-token record from the same capture after the O2 dropped.
	hsv15Record2017Burn = "pm 6 5.2 69 82 3.9 4.1 30.8 140.0 30.0 0.0 55 125 60 72 100.0 100.0 0 0.0 0.0 0.0 80 9.5 70 65 40 140 140 140.0 140.0 0.0 0.0 100.0 100.0 140 140 140.0 140.0 0.0 0.0 100.0 100.0 140 0.00 0.00 0.0 0.00 0.00 0.00 140.00 0 0 0 0 10 0 0 1 7 0 0 1 6 200 3 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 56426 6018 2880 10 90 0 db 2222 900 900 0"
)

func almostEqual(a, b float64) bool {
	return math.Abs(a-b) < 1e-9
}

// withCleanHAEntities isolates tests that register properties globally.
func withCleanHAEntities(t *testing.T) {
	t.Helper()
	saved := haEntities
	haEntities = map[string]haEntity{}
	t.Cleanup(func() { haEntities = saved })
}

func registerSMSForTest() *StatusRecord {
	r := newEmptyStatusRecord()
	registerStatusRecord(r)
	registerStoerungRecord(newEmptyStoerungRecord())
	registerKesselRecord(newEmptyKesselRecord())
	m := newMeldung()
	registerMeldung(&m)
	return r
}

func registerHSV15ForTest() *StatusRecord {
	r := newEmptyStatusRecord()
	registerHSV15StatusRecord(r)
	registerStoerungRecord(newEmptyStoerungRecord())
	m := newMeldung()
	registerMeldung(&m)
	return r
}

func TestSelectVariant(t *testing.T) {
	for _, tc := range []struct {
		name       string
		wantMin    int
		wantKessel bool
	}{
		{variantSMSV5, 48, true},
		{variantHSV15, 19, false},
	} {
		v, err := selectVariant(tc.name)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if v.name != tc.name || v.minFields != tc.wantMin || v.kesselEvents != tc.wantKessel {
			t.Errorf("%s: got %+v", tc.name, v)
		}
	}

	if _, err := selectVariant("foo"); err == nil || !strings.Contains(err.Error(), "sms-v5") || !strings.Contains(err.Error(), "hsv15") {
		t.Errorf("unknown variant: %v", err)
	}
}

func TestParseHSV15Mapping(t *testing.T) {
	if n := len(strings.Fields(hsv15Record2026)); n != 96 {
		t.Fatalf("2026 fixture has %d tokens, want 96", n)
	}
	if n := len(strings.Fields(hsv15Record2017Idle)); n != 94 {
		t.Fatalf("2017 idle fixture has %d tokens, want 94", n)
	}
	if n := len(strings.Fields(hsv15Record2017Ignition)); n != 94 {
		t.Fatalf("2017 ignition fixture has %d tokens, want 94", n)
	}

	r := newEmptyStatusRecord()
	if err := parseHSV15StatusRecord(strings.Fields(hsv15Record2026), r); err != nil {
		t.Fatal(err)
	}
	if r.Kesselzustand.Value != 10 {
		t.Errorf("Kesselzustand = %d, want 10", r.Kesselzustand.Value)
	}
	if r.O2InExhaustGas.Value != 0.0 {
		t.Errorf("O2 = %v, want 0.0", r.O2InExhaustGas.Value)
	}
	if r.BoilerTemperature.Value != 53 {
		t.Errorf("Kessel = %d, want 53", r.BoilerTemperature.Value)
	}
	if r.ExhaustGasTemperature.Value != 65 {
		t.Errorf("Rauchgas = %d, want 65", r.ExhaustGasTemperature.Value)
	}
	if r.CurrentOutdoorTemperature.Value != 4.0 || r.AverageOutdoorTemperature.Value != 3.8 {
		t.Errorf("außen = %v/%v, want 4.0/3.8", r.CurrentOutdoorTemperature.Value, r.AverageOutdoorTemperature.Value)
	}
	if r.FlowTemperatureCircuit1.Value != 40.9 || r.FlowTemperatureCircuit1Set.Value != 41.4 {
		t.Errorf("HK1 = %v/%v, want 40.9/41.4", r.FlowTemperatureCircuit1.Value, r.FlowTemperatureCircuit1Set.Value)
	}
	if r.BoilerTemperature1.Value != 47 {
		t.Errorf("Boiler1 = %d, want 47", r.BoilerTemperature1.Value)
	}
	if r.FeedRate.Value != 0 || r.BoilerSetTemperature.Value != 51 {
		t.Errorf("feed/set = %d/%d, want 0/51", r.FeedRate.Value, r.BoilerSetTemperature.Value)
	}
	if r.MotorCurrentFeedScrew.Value != 0 || r.MotorCurrentRoomDischarge.Value != 0 {
		t.Errorf("currents = %v/%v, want 0/0", r.MotorCurrentFeedScrew.Value, r.MotorCurrentRoomDischarge.Value)
	}

	r = newEmptyStatusRecord()
	if err := parseHSV15StatusRecord(strings.Fields(hsv15Record2017Idle), r); err != nil {
		t.Fatal(err)
	}
	if r.Kesselzustand.Value != 10 || r.O2InExhaustGas.Value != 0.7 ||
		r.BoilerTemperature.Value != 76 || r.ExhaustGasTemperature.Value != 110 {
		t.Errorf("2017 idle: state=%d O2=%v Kessel=%d Rauchgas=%d",
			r.Kesselzustand.Value, r.O2InExhaustGas.Value, r.BoilerTemperature.Value, r.ExhaustGasTemperature.Value)
	}
	if r.CurrentOutdoorTemperature.Value != 2.9 || r.AverageOutdoorTemperature.Value != 3.5 {
		t.Errorf("2017 außen = %v/%v", r.CurrentOutdoorTemperature.Value, r.AverageOutdoorTemperature.Value)
	}
	if r.FlowTemperatureCircuit1.Value != 30.7 || r.FlowTemperatureCircuit1Set.Value != 30.0 {
		t.Errorf("2017 HK1 = %v/%v", r.FlowTemperatureCircuit1.Value, r.FlowTemperatureCircuit1Set.Value)
	}
	if r.BoilerTemperature1.Value != 57 || r.FeedRate.Value != 0 || r.BoilerSetTemperature.Value != 72 {
		t.Errorf("2017 boiler/feed/set = %d/%d/%d", r.BoilerTemperature1.Value, r.FeedRate.Value, r.BoilerSetTemperature.Value)
	}

	r = newEmptyStatusRecord()
	if err := parseHSV15StatusRecord(strings.Fields(hsv15Record2017Ignition), r); err != nil {
		t.Fatal(err)
	}
	if r.Kesselzustand.Value != 6 || r.O2InExhaustGas.Value != 18.3 ||
		r.BoilerTemperature.Value != 70 || r.ExhaustGasTemperature.Value != 79 {
		t.Errorf("ignition: state=%d O2=%v Kessel=%d Rauchgas=%d",
			r.Kesselzustand.Value, r.O2InExhaustGas.Value, r.BoilerTemperature.Value, r.ExhaustGasTemperature.Value)
	}
	if r.FeedRate.Value != 60 || r.BoilerSetTemperature.Value != 72 {
		t.Errorf("ignition feed/set = %d/%d, want 60/72", r.FeedRate.Value, r.BoilerSetTemperature.Value)
	}
	if !almostEqual(r.MotorCurrentFeedScrew.Value, 0.078) {
		t.Errorf("feed current = %v, want 0.078", r.MotorCurrentFeedScrew.Value)
	}

	r = newEmptyStatusRecord()
	if err := parseHSV15StatusRecord(strings.Fields(hsv15Record2017Burn), r); err != nil {
		t.Fatal(err)
	}
	if r.O2InExhaustGas.Value != 5.2 || r.BoilerTemperature.Value != 69 || r.ExhaustGasTemperature.Value != 82 {
		t.Errorf("burn: O2=%v Kessel=%d Rauchgas=%d", r.O2InExhaustGas.Value, r.BoilerTemperature.Value, r.ExhaustGasTemperature.Value)
	}
}

func TestHSV15MinFields(t *testing.T) {
	fields := strings.Fields(hsv15Record2026)
	r := newEmptyStatusRecord()
	if err := parseHSV15StatusRecord(fields[:18], r); err == nil {
		t.Error("accepted an 18-token record")
	}
	if err := parseHSV15StatusRecord(fields[:19], r); err != nil {
		t.Errorf("rejected a 19-token record: %v", err)
	}
}

func TestParseIntValue(t *testing.T) {
	for _, tc := range []struct {
		in      string
		want    int
		wantErr bool
	}{
		{"65", 65, false},
		{"65.0", 65, false},
		{"65.00", 65, false},
		{"-3.0", -3, false},
		{"65.5", 0, true},
		{"abc", 0, true},
		{"", 0, true},
		{"NaN", 0, true},
		{"Inf", 0, true},
	} {
		got, err := parseIntValue(tc.in)
		if (err != nil) != tc.wantErr || (!tc.wantErr && got != tc.want) {
			t.Errorf("parseIntValue(%q) = %d, %v; want %d, err=%v", tc.in, got, err, tc.want, tc.wantErr)
		}
	}
}

func TestParseFieldAcceptsIntegralFloat(t *testing.T) {
	fields := strings.Fields(hsv15Record2026)
	fields[3] = "53.0"
	r := newEmptyStatusRecord()
	if err := parseHSV15StatusRecord(fields, r); err != nil {
		t.Fatal(err)
	}
	if r.BoilerTemperature.Value != 53 {
		t.Errorf("Kessel = %d, want 53", r.BoilerTemperature.Value)
	}

	fields[3] = "53.5"
	r = newEmptyStatusRecord()
	if err := parseHSV15StatusRecord(fields, r); err != nil {
		t.Fatal(err)
	}
	if r.BoilerTemperature.Value != 0 {
		t.Errorf("Kessel = %d after invalid value, want 0", r.BoilerTemperature.Value)
	}
}

func TestHSV15Registration(t *testing.T) {
	withCleanHAEntities(t)
	registerHSV15ForTest()

	if len(haEntities) != 18 {
		t.Fatalf("registered %d properties, want 18", len(haEntities))
	}
	if _, ok := haEntities["prozesswerte/kesselzustand"]; !ok {
		t.Error("kesselzustand not registered")
	}
	for _, key := range []string{
		"heizkreis2/vorlaufTemperatur",
		"prozesswerte/primaerLuftGeblaese",
		"prozesswerte/pufferTemperaturUnten",
		"kessel/DauerLetzteZuendung",
		"prozesswerte/o2Soll",
	} {
		if _, ok := haEntities[key]; ok {
			t.Errorf("%s registered for hsv15", key)
		}
	}
	retired := unregisteredKeys(haEntities)
	if len(retired) != 18 {
		t.Errorf("retired %d keys, want 18: %v", len(retired), retired)
	}
}

func TestSMSRegistrationAndRetirement(t *testing.T) {
	withCleanHAEntities(t)
	registerSMSForTest()

	if len(haEntities) != 30 {
		t.Fatalf("registered %d properties, want 30", len(haEntities))
	}
	if _, ok := haEntities["prozesswerte/kesselzustand"]; ok {
		t.Error("kesselzustand registered for sms-v5")
	}
	retired := unregisteredKeys(haEntities)
	if len(retired) != 6 {
		t.Errorf("retired %d keys, want 6: %v", len(retired), retired)
	}
	for _, key := range retired {
		if _, ok := knownProperties[key]; !ok {
			t.Errorf("retired key %s not in knownProperties", key)
		}
	}
}

func TestKnownPropertiesMatchRegisteredTypes(t *testing.T) {
	for _, register := range []func(){
		func() { withCleanHAEntities(t); registerSMSForTest() },
		func() { withCleanHAEntities(t); registerHSV15ForTest() },
	} {
		register()
		for key, entity := range haEntities {
			typ, ok := knownProperties[key]
			if !ok {
				t.Errorf("%s registered but not in knownProperties", key)
				continue
			}
			if typ != entity.DataType {
				t.Errorf("%s type = %v, knownProperties = %v", key, entity.DataType, typ)
			}
		}
	}
}

func TestNoSideEffectConstructors(t *testing.T) {
	withCleanHAEntities(t)
	newEmptyStatusRecord()
	newEmptyKesselRecord()
	newEmptyStoerungRecord()
	newMeldung()
	if len(haEntities) != 0 {
		t.Errorf("constructors registered %d properties", len(haEntities))
	}
}

func TestRetiredHomieTopics(t *testing.T) {
	withCleanHAEntities(t)
	registerHSV15ForTest()
	topics := retiredHomieTopics(haEntities)
	if len(topics) != 18*7 {
		t.Errorf("got %d retired topics, want %d", len(topics), 18*7)
	}
	found := false
	for _, topic := range topics {
		if topic == "homie/hargassner/heizkreis2/vorlaufTemperatur" {
			found = true
		}
		if topic == "homie/hargassner/prozesswerte/o2InAbgas" {
			t.Error("active O2 topic in retired topics")
		}
	}
	if !found {
		t.Error("missing heizkreis2 value topic")
	}
}

func TestHAComponentForRetiredBoolean(t *testing.T) {
	messages, err := haDiscoveryMessages(map[string]haEntity{}, map[string]bool{}, "homeassistant", "en")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := messages["homeassistant/binary_sensor/hargassner/stoerung_active/config"]; !ok {
		t.Error("missing binary_sensor config for stoerung/active")
	}
	if _, ok := messages["homeassistant/sensor/hargassner/stoerung_active/config"]; ok {
		t.Error("sensor config for boolean stoerung/active")
	}
	if payload := messages["homeassistant/sensor/hargassner/prozesswerte_o2Soll/config"]; payload != "" {
		t.Errorf("o2Soll config = %q, want empty", payload)
	}
}

func TestLayoutNames(t *testing.T) {
	if _, ok := controllerVariants[variantSMSV5]; !ok {
		t.Error("sms-v5 layout missing")
	}
	if _, ok := controllerVariants[variantHSV15]; !ok {
		t.Error("hsv15 layout missing")
	}
	if typ := knownProperties["prozesswerte/kesselzustand"]; typ != homie.TypeInteger {
		t.Errorf("kesselzustand type = %v", typ)
	}
}
