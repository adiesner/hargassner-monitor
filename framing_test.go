package main

import (
	"bufio"
	"strings"
	"testing"
)

func collectControllerRecords(t *testing.T, stream string) []string {
	t.Helper()
	scanner := bufio.NewScanner(strings.NewReader(stream))
	scanner.Split(scanControllerRecords)
	var tokens []string
	for scanner.Scan() {
		if scanner.Text() != "" {
			tokens = append(tokens, scanner.Text())
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return tokens
}

func TestScanControllerRecords(t *testing.T) {
	stream := "tm 2026-12-02 13:21:41\r" +
		"pm 10 0.0 53 \r\n\r\n" +
		"z 13:21:42 Kessel Start \n\r" +
		"tm 2026-12-02 13:21:43\r"
	want := []string{
		"tm 2026-12-02 13:21:41",
		"pm 10 0.0 53 ",
		"z 13:21:42 Kessel Start ",
		"tm 2026-12-02 13:21:43",
	}
	got := collectControllerRecords(t, stream)
	if len(got) != len(want) {
		t.Fatalf("got %d records (%q), want %d", len(got), got, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("record %d = %q, want %q", i, got[i], want[i])
		}
	}

	// A final record without a terminator is delivered at EOF.
	if got := collectControllerRecords(t, "pm 1 2"); len(got) != 1 || got[0] != "pm 1 2" {
		t.Errorf("unterminated record = %q", got)
	}
}

// The controller sends a CR-terminated tm record before each pm/z record.
// Splitting only on LF glued them together and every pm was lost.
func TestProcessControllerStreamParsesRecordsBehindTm(t *testing.T) {
	oldMeldung := meldung
	meldung = newMeldung()
	t.Cleanup(func() { meldung = oldMeldung })

	variant, err := selectVariant(variantHSV15)
	if err != nil {
		t.Fatal(err)
	}

	stream := "tm 2026-12-02 13:21:41\r" + hsv15Record2026 + "\n\r" +
		"tm 2026-12-02 13:21:42\rz 13:21:42 Kessel Start \n\r" +
		"tm 2026-12-02 13:21:43\r" + hsv15Record2017Ignition + "\n\r"

	r := newEmptyStatusRecord()
	if err := processControllerStream(strings.NewReader(stream), variant, r, false); err != nil {
		t.Fatal(err)
	}

	if r.Kesselzustand.Value != 6 {
		t.Errorf("Kesselzustand = %d, want 6", r.Kesselzustand.Value)
	}
	if r.O2InExhaustGas.Value != 18.3 {
		t.Errorf("O2 = %v, want 18.3", r.O2InExhaustGas.Value)
	}
	if r.BoilerTemperature.Value != 70 || r.ExhaustGasTemperature.Value != 79 {
		t.Errorf("Kessel/Rauchgas = %d/%d, want 70/79",
			r.BoilerTemperature.Value, r.ExhaustGasTemperature.Value)
	}
	if r.FeedRate.Value != 60 || r.BoilerSetTemperature.Value != 72 {
		t.Errorf("feed/set = %d/%d, want 60/72", r.FeedRate.Value, r.BoilerSetTemperature.Value)
	}
	if !almostEqual(r.MotorCurrentFeedScrew.Value, 0.078) {
		t.Errorf("feed current = %v, want 0.078", r.MotorCurrentFeedScrew.Value)
	}
	if meldung.Value != "Kessel Start" {
		t.Errorf("meldung = %q, want %q", meldung.Value, "Kessel Start")
	}
}

func TestProcessControllerStreamSMS(t *testing.T) {
	variant, err := selectVariant(variantSMSV5)
	if err != nil {
		t.Fatal(err)
	}
	stream := "tm 2026-12-02 13:21:41\r" + recordedPM + "\n\r"
	r := newEmptyStatusRecord()
	if err := processControllerStream(strings.NewReader(stream), variant, r, false); err != nil {
		t.Fatal(err)
	}
	if r.PrimaryAirFan.Value != 82 || r.O2InExhaustGas.Value != 7.6 {
		t.Errorf("SMS values = %d/%v, want 82/7.6", r.PrimaryAirFan.Value, r.O2InExhaustGas.Value)
	}
}
