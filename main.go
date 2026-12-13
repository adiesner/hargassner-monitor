package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	// The alpine image has no zoneinfo; embedded so that TZ works.
	_ "time/tzdata"
	"unicode/utf8"

	"github.com/creativeprojects/go-homie"
	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.bug.st/serial"
)

var mqttClient mqtt.Client
var homieDevice = homie.NewDevice(homieDeviceID, "Hargassner Heizung")
var nodeProcessWerte = homieDevice.AddNode("prozesswerte", "Prozesswerte", "Prozesswerte")
var nodeHeizkreis1 = homieDevice.AddNode("heizkreis1", "Heizkreis 1", "Heizkreis 1")
var nodeHeizkreis2 = homieDevice.AddNode("heizkreis2", "Heizkreis 2", "Heizkreis 2")
var nodeStoerung = homieDevice.AddNode("stoerung", "Störung", "Störung")
var nodeKessel = homieDevice.AddNode("kessel", "Kessel", "Kessel")

var stoerungRecord = newEmptyStoerungRecord()
var kesselRecord = newEmptyKesselRecord()

var meldung = newMeldung()

type MultiLanguageString struct {
	EN string
	DE string
}

func newMeldung() StatusField[string] {
	return StatusField[string]{
		Id:   "meldung",
		Name: MultiLanguageString{EN: "Message", DE: "Meldung"},
		Unit: "",
	}
}

func registerMeldung(field *StatusField[string]) {
	registerStatusField(field, nodeProcessWerte, "prozesswerte")
}

type StatusField[T any] struct {
	Id            string
	Value         T
	Name          MultiLanguageString
	Unit          string
	HomieProperty *homie.Property
	PromGauge     prometheus.Gauge
}

type StatusRecord struct {
	Kesselzustand              StatusField[int]
	PrimaryAirFan              StatusField[int]
	ExhaustFan                 StatusField[int]
	O2InExhaustGas             StatusField[float64]
	BoilerTemperature          StatusField[int]
	ExhaustGasTemperature      StatusField[int]
	CurrentOutdoorTemperature  StatusField[float64]
	AverageOutdoorTemperature  StatusField[float64]
	FlowTemperatureCircuit1    StatusField[float64]
	FlowTemperatureCircuit2    StatusField[float64]
	FlowTemperatureCircuit1Set StatusField[float64]
	FlowTemperatureCircuit2Set StatusField[float64]
	ReturnBoiler2BufferTemp    StatusField[int]
	BoilerTemperature1         StatusField[int]
	FeedRate                   StatusField[int]
	BoilerSetTemperature       StatusField[int]
	BoilerTemperature2SM       StatusField[float64]
	BufferTemperatureBottom    StatusField[int]
	BufferTemperatureTop       StatusField[int]
	MotorCurrentFeedScrew      StatusField[float64]
	MotorCurrentRoomDischarge  StatusField[float64]
	MotorCurrentAshDischarge   StatusField[float64]
	O2Set                      StatusField[float64]
}

type StoerungRecord struct {
	StoerungNr     StatusField[int]
	StoerungText   StatusField[string]
	StoerungActive StatusField[bool]
	LastActive     StatusField[string]
}

type KesselRecord struct {
	DauerLetzteZuendung        StatusField[int]
	DauerLetzterLeistungsbrand StatusField[int]
	AnzahlZuendungen           StatusField[int]
	lastZuendungStart          time.Time
	lastLeistungsbrandStart    time.Time
}

func newEmptyKesselRecord() *KesselRecord {
	return &KesselRecord{
		DauerLetzteZuendung:        StatusField[int]{Id: "DauerLetzteZuendung", Name: MultiLanguageString{EN: "Duration Last Ignition", DE: "Dauer letzte Zündung"}, Unit: "s"},
		DauerLetzterLeistungsbrand: StatusField[int]{Id: "DauerLetzterLeistungsbrand", Name: MultiLanguageString{EN: "Duration Last Power Fire", DE: "Dauer letzter Leistungsbrand"}, Unit: "s"},
		AnzahlZuendungen:           StatusField[int]{Id: "AnzahlZuendungen", Name: MultiLanguageString{EN: "Number of Ignitions", DE: "Anzahl Zündungen"}, Unit: ""},
	}
}

func registerKesselRecord(r *KesselRecord) {
	registerStatusField(&r.DauerLetzteZuendung, nodeKessel, "kessel")
	registerStatusField(&r.DauerLetzterLeistungsbrand, nodeKessel, "kessel")
	registerStatusField(&r.AnzahlZuendungen, nodeKessel, "kessel")
}

func newEmptyStoerungRecord() *StoerungRecord {
	return &StoerungRecord{
		StoerungNr:     StatusField[int]{Id: "nr", Name: MultiLanguageString{EN: "Error Number", DE: "Störungsnummer"}, Unit: ""},
		StoerungText:   StatusField[string]{Id: "text", Name: MultiLanguageString{EN: "Error Text", DE: "Störungstext"}, Unit: ""},
		StoerungActive: StatusField[bool]{Id: "active", Name: MultiLanguageString{EN: "Error Active", DE: "Störung Aktiv"}, Unit: ""},
		LastActive:     StatusField[string]{Id: "lastActive", Name: MultiLanguageString{EN: "Last Active", DE: "Letzte Aktivität"}, Unit: ""},
	}
}

func registerStoerungRecord(r *StoerungRecord) {
	registerStatusField(&r.StoerungNr, nodeStoerung, "stoerung")
	registerStatusField(&r.StoerungText, nodeStoerung, "stoerung")
	registerStatusField(&r.StoerungActive, nodeStoerung, "stoerung")
	registerStatusField(&r.LastActive, nodeStoerung, "stoerung")
}

func (field *StatusField[T]) SetValue(value T) {
	field.Value = value
	if field.HomieProperty != nil {
		field.HomieProperty.Set(value)
	}
	if field.PromGauge != nil {
		switch v := any(value).(type) {
		case int:
			field.PromGauge.Set(float64(v))
		case float64:
			field.PromGauge.Set(v)
		case bool:
			if v {
				field.PromGauge.Set(1)
			} else {
				field.PromGauge.Set(0)
			}
		}
	}
}

func newEmptyStatusRecord() *StatusRecord {
	return &StatusRecord{
		Kesselzustand:              StatusField[int]{Id: "kesselzustand", Name: MultiLanguageString{EN: "Boiler State", DE: "Kesselzustand"}, Unit: ""},
		PrimaryAirFan:              StatusField[int]{Id: "primaerLuftGeblaese", Name: MultiLanguageString{EN: "Primary Air Fan", DE: "Primärluftgebläse"}, Unit: "%"},
		ExhaustFan:                 StatusField[int]{Id: "saugluftGeblaese", Name: MultiLanguageString{EN: "Exhaust Fan", DE: "Saugluftgebläse"}, Unit: "%"},
		O2InExhaustGas:             StatusField[float64]{Id: "o2InAbgas", Name: MultiLanguageString{EN: "O2 in Exhaust Gas", DE: "O2 im Abgas"}, Unit: "%"},
		BoilerTemperature:          StatusField[int]{Id: "kesselTemperatur", Name: MultiLanguageString{EN: "Boiler Temperature", DE: "Kesseltemperatur"}, Unit: "°C"},
		ExhaustGasTemperature:      StatusField[int]{Id: "rauchgasTemperatur", Name: MultiLanguageString{EN: "Exhaust Gas Temperature", DE: "Rauchgastemperatur"}, Unit: "°C"},
		CurrentOutdoorTemperature:  StatusField[float64]{Id: "aussenTemperaturAktuell", Name: MultiLanguageString{EN: "Current Outdoor Temperature", DE: "Außentemperatur aktuell"}, Unit: "°C"},
		AverageOutdoorTemperature:  StatusField[float64]{Id: "aussenTemperaturGemittelt", Name: MultiLanguageString{EN: "Average Outdoor Temperature", DE: "Außentemperatur gemittelt"}, Unit: "°C"},
		FlowTemperatureCircuit1:    StatusField[float64]{Id: "vorlaufTemperatur", Name: MultiLanguageString{EN: "Flow Temperature Circuit 1", DE: "Vorlauftemperatur Kreis 1"}, Unit: "°C"},
		FlowTemperatureCircuit2:    StatusField[float64]{Id: "vorlaufTemperatur", Name: MultiLanguageString{EN: "Flow Temperature Circuit 2", DE: "Vorlauftemperatur Kreis 2"}, Unit: "°C"},
		FlowTemperatureCircuit1Set: StatusField[float64]{Id: "vorlaufSollTemperatur", Name: MultiLanguageString{EN: "Flow Temperature Circuit 1 Set", DE: "Soll-Vorlauftemperatur Kreis 1"}, Unit: "°C"},
		FlowTemperatureCircuit2Set: StatusField[float64]{Id: "vorlaufSollTemperatur", Name: MultiLanguageString{EN: "Flow Temperature Circuit 2 Set", DE: "Soll-Vorlauftemperatur Kreis 2"}, Unit: "°C"},
		ReturnBoiler2BufferTemp:    StatusField[int]{Id: "ruecklaufBoiler2", Name: MultiLanguageString{EN: "Return Boiler to Buffer Temperature", DE: "Rücklauftemperatur Boiler2"}, Unit: "°C"},
		BoilerTemperature1:         StatusField[int]{Id: "boiler1Temperatur", Name: MultiLanguageString{EN: "Boiler Temperature 1", DE: "Boilertemperatur 1"}, Unit: "°C"},
		FeedRate:                   StatusField[int]{Id: "foerderMenge", Name: MultiLanguageString{EN: "Feed Rate", DE: "Fördermenge"}, Unit: "%"},
		BoilerSetTemperature:       StatusField[int]{Id: "boiler1SollTemperatur", Name: MultiLanguageString{EN: "Boiler1 Set Temperature", DE: "Solltemperatur Boiler1"}, Unit: "°C"},
		BoilerTemperature2SM:       StatusField[float64]{Id: "BoilerTemperature2SM", Name: MultiLanguageString{EN: "Boiler Temperature 2", DE: "Boilertemperatur 2"}, Unit: "°C"},
		BufferTemperatureBottom:    StatusField[int]{Id: "pufferTemperaturUnten", Name: MultiLanguageString{EN: "Buffer Temperature Bottom", DE: "Puffertemperatur unten"}, Unit: "°C"},
		BufferTemperatureTop:       StatusField[int]{Id: "pufferTemperaturOben", Name: MultiLanguageString{EN: "Buffer Temperature Top", DE: "Puffertemperatur oben"}, Unit: "°C"},
		MotorCurrentFeedScrew:      StatusField[float64]{Id: "stromEinschub", Name: MultiLanguageString{EN: "Motor Current Feed Screw", DE: "Strom Einschub"}, Unit: "A"},
		MotorCurrentAshDischarge:   StatusField[float64]{Id: "stromAscheaustragung", Name: MultiLanguageString{EN: "Motor Current Ash Discharge", DE: "Strom Ascheaustragung"}, Unit: "A"},
		MotorCurrentRoomDischarge:  StatusField[float64]{Id: "stromRaumaustragung", Name: MultiLanguageString{EN: "Motor Current Room Discharge", DE: "Strom Raumaustragung"}, Unit: "A"},
		O2Set:                      StatusField[float64]{Id: "o2Soll", Name: MultiLanguageString{EN: "O2 Set Value", DE: "O2-Sollwert"}, Unit: "%"},
	}

}

// lastSerialData is the time of the last line read from the serial port in
// Unix nanoseconds. It starts at the start time, which grants maxDataAge for
// the first line.
var lastSerialData atomic.Int64

// maxDataAge is the time without serial data after which the monitor is not
// ready (HARGASSNER_MAX_DATA_AGE).
var maxDataAge = 5 * time.Minute

// readinessProblems returns why the monitor is not ready, or nil. A blocked
// serial read (controller off, cable loose while the USB adapter is still
// present) causes no error, so it is detected by the age of the last data.
func readinessProblems(now time.Time, mqttConnected bool) []string {
	var problems []string
	if !mqttConnected {
		problems = append(problems, "mqtt not connected")
	}
	age := now.Sub(time.Unix(0, lastSerialData.Load()))
	if age > maxDataAge {
		problems = append(problems, fmt.Sprintf("no data from serial port for %s (max %s)", age.Round(time.Second), maxDataAge))
	}
	return problems
}

// lastSerialDataSeconds returns lastSerialData as Unix seconds for the
// hargassner_serial_last_data_timestamp_seconds gauge. Alerting on
// time() minus this value detects missing data independently of the season;
// the process values themselves can legitimately stay constant for hours.
func lastSerialDataSeconds() float64 {
	return float64(lastSerialData.Load()) / float64(time.Second)
}

func readinessProbe(w http.ResponseWriter, r *http.Request) {
	problems := readinessProblems(time.Now(), mqttClient != nil && mqttClient.IsConnectionOpen())
	if len(problems) > 0 {
		http.Error(w, strings.Join(problems, "\n"), http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusOK)
	w.Write([]byte("Service is ready"))
}

// parseIntValue accepts both integer ("65") and integral float ("65.0")
// representations that the controllers use for integer fields.
func parseIntValue(value string) (int, error) {
	if parsed, err := strconv.Atoi(value); err == nil {
		return parsed, nil
	}
	parsed, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return 0, err
	}
	if math.IsNaN(parsed) || math.IsInf(parsed, 0) || parsed != math.Trunc(parsed) {
		return 0, fmt.Errorf("not an integer: %q", value)
	}
	if parsed < float64(math.MinInt) || parsed > float64(math.MaxInt) {
		return 0, fmt.Errorf("integer out of range: %q", value)
	}
	return int(parsed), nil
}

// parseField parses fields[index] into field. An optional scale multiplies
// float values (e.g. mA to A); it is not supported for other types.
func parseField[T any](fields []string, index int, field *StatusField[T], scale ...float64) {
	if index >= len(fields) {
		log.Fatalf("index %d out of range for fields", index)
	}
	factor := 1.0
	if len(scale) > 0 {
		factor = scale[0]
	}
	value := fields[index]
	var fieldValue T
	switch any(field.Value).(type) {
	case int:
		if factor != 1 {
			log.Fatalf("scale not supported for int field %s", field.Id)
		}
		parsedValue, err := parseIntValue(value)
		if err != nil {
			log.Printf("invalid int field[%d] [%s]: %v (fields: %s)", index, field.Id, err, strings.Join(fields, "|"))
			return
		}
		fieldValue = any(parsedValue).(T)
	case float64:
		parsedValue, err := strconv.ParseFloat(value, 64)
		if err != nil {
			log.Printf("invalid float field[%d] [%s]: %v (fields: %s)", index, field.Id, err, strings.Join(fields, "|"))
			return
		}
		fieldValue = any(parsedValue * factor).(T)
	case string:
		if factor != 1 {
			log.Fatalf("scale not supported for string field %s", field.Id)
		}
		fieldValue = any(value).(T)
	default:
		log.Fatalf("unsupported consumer type for field %s at %d", field.Id, index)
	}
	field.SetValue(fieldValue)
}

func parseStatusRecord(fields []string, record *StatusRecord) error {
	if len(fields) < 48 {
		return fmt.Errorf("not enough fields")
	}

	parseField(fields, 1, &record.PrimaryAirFan)
	parseField(fields, 2, &record.ExhaustFan)
	parseField(fields, 3, &record.O2InExhaustGas)
	parseField(fields, 4, &record.BoilerTemperature)
	parseField(fields, 5, &record.ExhaustGasTemperature)
	parseField(fields, 6, &record.CurrentOutdoorTemperature)
	parseField(fields, 7, &record.AverageOutdoorTemperature)
	parseField(fields, 8, &record.FlowTemperatureCircuit1)
	parseField(fields, 9, &record.FlowTemperatureCircuit2)
	parseField(fields, 10, &record.FlowTemperatureCircuit1Set)
	parseField(fields, 11, &record.FlowTemperatureCircuit2Set)
	parseField(fields, 12, &record.ReturnBoiler2BufferTemp)
	parseField(fields, 13, &record.BoilerTemperature1)
	parseField(fields, 14, &record.FeedRate)
	parseField(fields, 15, &record.BoilerSetTemperature)
	// The mapping from here on was derived from a 26 h raw recording on
	// SMS V5.0i firmware (see issue #69). Fields 16 to 18 (underpressure)
	// and 25 (HK2 FR25) only carried constants (0 or 140 = no sensor) and
	// are not published.
	parseField(fields, 24, &record.BoilerTemperature2SM)
	// Assumed buffer sensors; confirm against the controller display.
	parseField(fields, 41, &record.BufferTemperatureBottom)
	parseField(fields, 42, &record.BufferTemperatureTop)
	// Field 44 runs with the feed screw, 45 as well and alone at the start of
	// ash removal, 46 only while the grate is cleaned.
	parseField(fields, 44, &record.MotorCurrentFeedScrew)
	parseField(fields, 45, &record.MotorCurrentRoomDischarge)
	parseField(fields, 46, &record.MotorCurrentAshDischarge)
	// Assumed O2 set value (8 to 9.7 %); confirm against the display.
	parseField(fields, 47, &record.O2Set)

	return nil
}

func registerStatusRecord(r *StatusRecord) {
	registerStatusField(&r.PrimaryAirFan, nodeProcessWerte, "prozesswerte")
	registerStatusField(&r.ExhaustFan, nodeProcessWerte, "prozesswerte")
	registerStatusField(&r.O2InExhaustGas, nodeProcessWerte, "prozesswerte")
	registerStatusField(&r.BoilerTemperature, nodeProcessWerte, "prozesswerte")
	registerStatusField(&r.ExhaustGasTemperature, nodeProcessWerte, "prozesswerte")
	registerStatusField(&r.CurrentOutdoorTemperature, nodeProcessWerte, "prozesswerte")
	registerStatusField(&r.AverageOutdoorTemperature, nodeProcessWerte, "prozesswerte")
	registerStatusField(&r.FlowTemperatureCircuit1, nodeHeizkreis1, "heizkreis1")
	registerStatusField(&r.FlowTemperatureCircuit2, nodeHeizkreis2, "heizkreis2")
	registerStatusField(&r.FlowTemperatureCircuit1Set, nodeHeizkreis1, "heizkreis1")
	registerStatusField(&r.FlowTemperatureCircuit2Set, nodeHeizkreis2, "heizkreis2")
	registerStatusField(&r.ReturnBoiler2BufferTemp, nodeProcessWerte, "prozesswerte")
	registerStatusField(&r.BoilerTemperature1, nodeProcessWerte, "prozesswerte")
	registerStatusField(&r.FeedRate, nodeProcessWerte, "prozesswerte")
	registerStatusField(&r.BoilerSetTemperature, nodeProcessWerte, "prozesswerte")
	registerStatusField(&r.BoilerTemperature2SM, nodeProcessWerte, "prozesswerte")
	registerStatusField(&r.BufferTemperatureBottom, nodeProcessWerte, "prozesswerte")
	registerStatusField(&r.BufferTemperatureTop, nodeProcessWerte, "prozesswerte")
	registerStatusField(&r.MotorCurrentFeedScrew, nodeProcessWerte, "prozesswerte")
	registerStatusField(&r.MotorCurrentAshDischarge, nodeProcessWerte, "prozesswerte")
	registerStatusField(&r.MotorCurrentRoomDischarge, nodeProcessWerte, "prozesswerte")
	registerStatusField(&r.O2Set, nodeProcessWerte, "prozesswerte")
}

func getEnv(name string, defaultValue string) string {
	value := os.Getenv(name)
	if value == "" {
		return defaultValue
	}
	return value
}

// topicToValue is a map of topics to values to avoid sending the same value multiple times
var topicToValue = make(map[string]string)

// onSet handles the setting of a topic's value and publishes the value if it has changed.
// It ensures that blank strings are not sent for non-string data types.
//
// Parameters:
//   - topic: The topic whose value is being set.
//   - value: The new value to set for the topic.
//   - dataType: The data type of the property being set.
//
// Behavior:
//   - If the value is "<nil>", it is converted to an empty string.
//   - If the value is an empty string and the data type is not a string, the function returns without publishing.
//   - If the value has changed from the previous value for the topic, it updates the value and publishes it.
func onSet(topic, value string, dataType homie.PropertyType) {
	if value == "<nil>" {
		value = ""
	}
	if value == "" && dataType != homie.TypeString {
		// don't send a blank string on anything else than a string data type
		return
	}
	// Publish the values only when it really changes
	if topicToValue[topic] != value {
		topicToValue[topic] = value
		publish(topic, value)
	}
}

// publish sends a property value retained, as the Homie convention requires.
// Values are only published when they change, so without retain a subscriber
// that (re)connects later, e.g. Home Assistant after a restart, never sees a
// value that stays constant (motor currents, error number).
func publish(topic, value string) {
	mqttClient.Publish(topic, 0, true, value)
}

func onConnectionLost(client mqtt.Client, err error) {
	log.Printf("MQTT connection lost: %v", err)
	for k := range topicToValue {
		delete(topicToValue, k)
	}
}

func onConnected(client mqtt.Client) {
	log.Printf("Connected to MQTT broker")
	// Set the state before publishing: SetState itself publishes without the
	// retain flag, so only publishAllHomieAttributes stores it on the broker.
	homieDevice.SetState(homie.StateReady)
	publishAllHomieAttributes()
	for _, topic := range retiredHomieTopics(haEntities) {
		mqttClient.Publish(topic, 0, true, "")
	}
	publishHADiscovery()
}

func publishAllHomieAttributes() {
	// get the full homie definition to send to MQTT - you only need to send it once unless it's changing over time
	for _, attribute := range homieDevice.GetHomieAttributes() {
		mqttClient.Publish(attribute.Topic, 0, true, attribute.Value)
	}
}

func getStoerungText(stoerNr int) string {
	stoerungText := map[int]string{
		1:  "Sicherung F25 defekt",
		2:  "Elektronischer Motorschutz Einschubschnecke ausgelöst",
		3:  "Elektronischer Motorschutz Raumaustragung ausgelöst",
		4:  "Elektronischer Motorschutz Ascheaustragung ausgelöst",
		5:  "Sicherheitsthermostat (STB)",
		6:  "Rücklaufzeit überschritten",
		7:  "Endschalter Deckel offen",
		8:  "Brennraum überfüllt",
		9:  "Brandschutzklappe öffnet nicht",
		10: "Zündzeit überschritten",
		11: "Minimale Rauchgastemperatur unterschritten",
		12: "Initiator Entaschung",
		13: "Überstrom Einschubschnecke",
		14: "Überstrom Raumaustragung",
		15: "Überstrom Aschenaustragung",
		16: "Rauchgasfühler falsch angeschlossen",
		17: "Rauchgasfühler Unterbrechung",
		18: "Kesselfühler Kurzschluss",
		19: "Kesselfühler Unterbrechung",
		20: "Boilerfühler 1 Kurzschluss",
	}

	text, ok := stoerungText[stoerNr]
	if !ok {
		text = "Unbekannte Störung"
	}
	return text
}

func registerStatusField[T any](field *StatusField[T], node *homie.Node, nodeName string) {

	var propertyType homie.PropertyType

	switch any(field.Value).(type) {
	case int:
		propertyType = homie.TypeInteger
	case float64:
		propertyType = homie.TypeFloat
	case bool:
		propertyType = homie.TypeBoolean
	case string:
		propertyType = homie.TypeString
	default:
		log.Fatalf("unsupported type of field %s", field.Id)
	}
	field.HomieProperty = node.AddProperty(field.Id, field.Name.EN, propertyType).SetUnit(field.Unit)
	registerHAEntity(haEntity{Node: nodeName, Property: field.Id, Name: field.Name, Unit: field.Unit, DataType: propertyType})

	if propertyType != homie.TypeString {
		name := "hargassner_" + nodeName + "_" + strings.ReplaceAll(field.Id, "-", "_")
		gauge := prometheus.NewGauge(prometheus.GaugeOpts{
			Name: name,
			Help: field.Name.DE,
		})
		if err := prometheus.Register(gauge); err != nil {
			log.Printf("could not register prometheus gauge for %s (%s): %v", field.Id, name, err)
		} else {
			field.PromGauge = gauge
		}
	}
}

var (
	version = "dev"
	commit  = "unknown"
	build   = "unknown"
)

func main() {

	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Printf("Version: %s (build %s, commit %s) \n", version, build, commit)
		return
	}

	log.Printf("Starting hargassner-monitor version %s (build %s, commit %s)", version, build, commit)

	variant, err := selectVariant(getEnv("HARGASSNER_VARIANT", variantSMSV5))
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("Using controller variant %s", variant.name)

	serialDevice := getEnv("HARGASSNER_SERIAL_DEVICE", "/dev/ttyUSB0")

	if value := getEnv("HARGASSNER_MAX_DATA_AGE", ""); value != "" {
		parsed, err := time.ParseDuration(value)
		if err != nil || parsed <= 0 {
			log.Fatalf("invalid HARGASSNER_MAX_DATA_AGE %q: must be a positive duration like 5m", value)
		}
		maxDataAge = parsed
	}
	lastSerialData.Store(time.Now().UnixNano())

	logRaw := getEnv("HARGASSNER_LOG_RAW", "") == "true"

	mode := &serial.Mode{
		BaudRate: 19200,
		Parity:   serial.NoParity,
		DataBits: 8,
		StopBits: serial.OneStopBit,
	}

	port, err := serial.Open(serialDevice, mode)
	if err != nil {
		log.Fatalf("could not open %s: %s", serialDevice, err)
	}

	statusRecord := newEmptyStatusRecord()
	variant.register(statusRecord)
	registerStoerungRecord(stoerungRecord)
	registerMeldung(&meldung)
	if variant.kesselEvents {
		registerKesselRecord(kesselRecord)
	}

	discovery, err := parseHADiscovery(getEnv("HARGASSNER_HA_DISCOVERY", ""))
	if err != nil {
		log.Fatalf("invalid HARGASSNER_HA_DISCOVERY: %v", err)
	}
	haDiscoverySelected = discovery
	haDiscoveryPrefix = getEnv("HARGASSNER_HA_DISCOVERY_PREFIX", haDiscoveryPrefix)
	haLanguage = getEnv("HARGASSNER_HA_LANGUAGE", haLanguage)
	if haLanguage != "en" && haLanguage != "de" {
		log.Fatalf("invalid HARGASSNER_HA_LANGUAGE %q: must be en or de", haLanguage)
	}

	homieDevice.OnSet(onSet)

	httpPort := getEnv("HARGASSNER_MONITOR_PORT", "8080")

	log.Printf("HTTP service is listening on port %s", httpPort)

	readinessEndpoint := "/readiness"
	http.HandleFunc(readinessEndpoint, readinessProbe)
	log.Printf("Readiness endpoint is %s (max data age %s)", readinessEndpoint, maxDataAge)

	stoerungEndpoint := "/stoerung"
	http.HandleFunc(stoerungEndpoint, handleStoerung)
	log.Printf("Stoerung endpoint is %s", stoerungEndpoint)
	prometheus.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Name: "hargassner_serial_last_data_timestamp_seconds",
		Help: "Unix time of the last line read from the serial port (process start until the first line)",
	}, lastSerialDataSeconds))

	metricsEndpoint := "/metrics"
	http.Handle(metricsEndpoint, promhttp.Handler())
	log.Printf("Metrics endpoint is %s", metricsEndpoint)

	go func() {
		log.Fatal(http.ListenAndServe(":"+httpPort, nil))
	}()

	opts := mqtt.NewClientOptions().
		AddBroker(getEnv("HARGASSNER_MQTT_BROKER", "tcp://localhost:1883")).
		SetClientID(getEnv("HARGASSNER_MQTT_CLIENT_ID", "hargassner-monitor")).
		SetUsername(getEnv("HARGASSNER_MQTT_USER", "")).
		SetPassword(getEnv("HARGASSNER_MQTT_PASSWORD", ""))

	opts.SetAutoReconnect(true)

	opts.OnConnectionLost = onConnectionLost
	opts.OnConnect = onConnected

	log.Printf("Connecting to MQTT broker %s", opts.Servers[0])

	mqttClient = mqtt.NewClient(opts)
	// onConnected publishes the Homie attributes on every (re)connect.
	if token := mqttClient.Connect(); token.Wait() && token.Error() != nil {
		log.Fatal(token.Error())
	}

	log.Printf("Reading from on %s", serialDevice)

	// handle signals for graceful shutdown
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)

	done := make(chan bool, 1)

	go func() {
		err := processControllerStream(port, variant, statusRecord, logRaw)
		if err != nil && err.Error() != "Port has been closed" {
			log.Printf("error reading from serial: %v", err)
		}
		done <- true
	}()

	select {
	case <-sigs:
		log.Println("Received signal, shutting down...")
	case <-done:
		log.Println("Serial reader finished, shutting down...")
	}

	if mqttClient != nil && mqttClient.IsConnected() {
		log.Println("Setting Homie state to disconnected")
		homieDevice.SetState(homie.StateDisconnected)
		publishAllHomieAttributes()
		mqttClient.Disconnect(250)
	}
	port.Close()
	log.Println("Shutdown complete")
}

// latin1ToUTF8 converts a line from the controller to UTF-8. The controller
// sends ISO-8859-1 (e.g. "Z\xfcndung"), but Homie requires UTF-8 payloads, and
// consumers such as Home Assistant reject the raw bytes. Every ISO-8859-1 byte
// maps to the Unicode code point of the same value. A line that already is
// valid UTF-8 is returned unchanged, in case a firmware sends UTF-8.
func latin1ToUTF8(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	runes := make([]rune, len(s))
	for i := 0; i < len(s); i++ {
		runes[i] = rune(s[i])
	}
	return string(runes)
}

// scanControllerRecords splits the serial stream into records. The controller
// terminates tm records with CR only and pm/z records with LF, so a reader
// that splits only on LF would glue a tm record to the following pm/z record
// and lose the data.
func scanControllerRecords(data []byte, atEOF bool) (advance int, token []byte, err error) {
	if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// processControllerStream reads and dispatches the controller's tm, pm and z
// records until the reader fails.
func processControllerStream(r io.Reader, variant controllerVariant, statusRecord *StatusRecord, logRaw bool) error {
	scanner := bufio.NewScanner(r)
	scanner.Split(scanControllerRecords)
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			continue
		}
		lastSerialData.Store(time.Now().UnixNano())
		handleControllerLine(line, variant, statusRecord, logRaw)
	}
	return scanner.Err()
}

func handleControllerLine(line string, variant controllerVariant, statusRecord *StatusRecord, logRaw bool) {
	line, err := strconv.Unquote(strings.Replace(strconv.Quote(line), `\\x`, `\x`, -1))
	if err != nil {
		log.Printf("error unquoting line: %v", err)
		return
	}

	line = latin1ToUTF8(line)

	if logRaw {
		log.Printf("raw: %q", line)
	}

	fields := strings.Fields(strings.TrimSpace(line))
	if len(fields) == 0 {
		return
	}

	switch fields[0] {
	case "tm":
		// Timestamp record; the controller sends it before a pm/z record.
	case "pm":
		if err := variant.parse(fields, statusRecord); err != nil {
			log.Println("Error parsing status record:", err)
		}
	case "z":
		handleZRecord(fields, line)
	default:
		fmt.Printf("Unknown record receive:%s\n", line)
	}
}

// now is replaceable in tests.
var now = time.Now

// controllerTimestamp turns the time of day of a controller record
// ("15:04:05", local time of the controller) into an RFC 3339 timestamp. The
// record carries no date: it is taken from now, and a time more than an hour
// ahead of now belongs to the previous day (record from before midnight).
// Set TZ to the time zone of the controller.
func controllerTimestamp(clock string, now time.Time) string {
	t, err := time.ParseInLocation("15:04:05", clock, now.Location())
	if err != nil {
		log.Printf("invalid time %q in record: %v", clock, err)
		return now.Format(time.RFC3339)
	}
	t = time.Date(now.Year(), now.Month(), now.Day(), t.Hour(), t.Minute(), t.Second(), 0, now.Location())
	if t.After(now.Add(time.Hour)) {
		t = t.AddDate(0, 0, -1)
	}
	return t.Format(time.RFC3339)
}

func handleZRecord(fields []string, line string) {

	log.Printf("Handling Z record: fields:[%s]", strings.Join(fields, "|"))

	if fields[2] == "Kessel" && len(fields) >= 4 {
		timestamp, err := time.Parse("15:04:05", fields[1])
		if err == nil {
			field3 := fields[3]
			isZuendung := strings.HasPrefix(field3, "Z") && strings.HasSuffix(field3, "ndung")
			if !isZuendung && strings.HasPrefix(field3, "Z") && (strings.HasSuffix(field3, "ndungen") || strings.Contains(field3, "ndung")) {
				isZuendung = true
			}

			switch {
			case isZuendung:
				if len(fields) >= 4 {
					// "z|14:10:40|Kessel|Zündung" -> Start der Zündung
					kesselRecord.lastZuendungStart = timestamp
					kesselRecord.AnzahlZuendungen.SetValue(kesselRecord.AnzahlZuendungen.Value + 1)
				}
			case field3 == "Leistungsbrand":
				// "z|14:20:20|Kessel|Leistungsbrand" -> Beginn Leistungsbrand
				// Zündung endet hier
				if !kesselRecord.lastZuendungStart.IsZero() {
					duration := timestamp.Sub(kesselRecord.lastZuendungStart)
					kesselRecord.DauerLetzteZuendung.SetValue(int(duration.Seconds()))
					kesselRecord.lastZuendungStart = time.Time{} // Reset
				}
				kesselRecord.lastLeistungsbrandStart = timestamp
			case field3 == "Aus":
				// "z|18:00:32|Kessel|Aus" -> Leistungsbrand endet
				if !kesselRecord.lastLeistungsbrandStart.IsZero() {
					duration := timestamp.Sub(kesselRecord.lastLeistungsbrandStart)
					kesselRecord.DauerLetzterLeistungsbrand.SetValue(int(duration.Seconds()))
					kesselRecord.lastLeistungsbrandStart = time.Time{} // Reset
				}
			}
		}
	}

	isStoerung := strings.HasPrefix(fields[2], "St") && strings.HasSuffix(fields[2], "rung")
	if isStoerung {
		// 0.1........2........3...4.5
		// z 18:39:41 Stoerung Set 7 Stop:1
		// 0.1........2.......3....4
		// z 18:40:16 Störung Quit 0007

		var active bool
		switch fields[3] {
		case "Set":
			active = true
		case "Quit":
			active = false
		default:
			log.Printf("Unexpected value of fields[3] (%s): %s (line: %s)", fields[3], "Set or Quit", line)
			return
		}

		stoerNr, err := strconv.Atoi(fields[4])
		if err != nil {
			log.Printf("Unexpected value of fields[4] (%s): %s (line: %s)", fields[4], err, line)
			return
		}
		stoerungText := getStoerungText(stoerNr)

		if active {
			log.Printf("Störung %d: %s", stoerNr, stoerungText)
		} else {
			log.Printf("Quit Störung %d: %s", stoerNr, stoerungText)
		}

		lastChange := controllerTimestamp(fields[1], now())

		stoerungRecord.StoerungNr.SetValue(stoerNr)
		stoerungRecord.StoerungText.SetValue(stoerungText)
		stoerungRecord.StoerungActive.SetValue(active)
		stoerungRecord.LastActive.SetValue(lastChange)

	} else {
		message := strings.Join(fields[2:], " ")
		meldung.SetValue(message)
	}
}

type StoerungRequest struct {
	StoerNr      int    `json:"stoerNr"`
	StoerMeldung string `json:"stoerMeldung"`
}

type StoerungResponse struct {
	StoerNr      int    `json:"stoerNr"`
	StoerMeldung string `json:"stoerMeldung"`
	Since        string `json:"since"`
}

func handleStoerung(w http.ResponseWriter, r *http.Request) {

	switch r.Method {
	case "POST":
		setStoerungHandler(w, r)
	case "DELETE":
		resetStoerungHandler(w)
	case "GET":
		getStoerung(w)
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}

}

func getStoerung(w http.ResponseWriter) {

	if !stoerungRecord.StoerungActive.Value {
		http.Error(w, "No Stoerung", http.StatusNotFound)
		return
	}
	stoerung := StoerungResponse{
		StoerNr:      stoerungRecord.StoerungNr.Value,
		StoerMeldung: stoerungRecord.StoerungText.Value,
		Since:        stoerungRecord.LastActive.Value,
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(stoerung); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func setStoerungHandler(w http.ResponseWriter, r *http.Request) {

	var req StoerungRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	// Update the stoerungRecord with the new values
	stoerungRecord.StoerungNr.SetValue(req.StoerNr)
	if req.StoerMeldung == "" {
		req.StoerMeldung = getStoerungText(req.StoerNr)
	}
	stoerungRecord.StoerungText.SetValue(req.StoerMeldung)
	stoerungRecord.StoerungActive.SetValue(true)
	stoerungRecord.LastActive.SetValue(now().Format(time.RFC3339))

	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "Störung updated successfully")
}

func resetStoerungHandler(w http.ResponseWriter) {
	// Reset the stoerungRecord to default values
	stoerungRecord.StoerungActive.SetValue(false)
	stoerungRecord.StoerungNr.SetValue(0)
	stoerungRecord.StoerungText.SetValue("")
	stoerungRecord.LastActive.SetValue(now().Format(time.RFC3339))

	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "Störung reset successfully")
}
