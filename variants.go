package main

import "fmt"

const (
	variantSMSV5 = "sms-v5"
	variantHSV15 = "hsv15"
)

// controllerVariant selects the pm record layout of the controller.
type controllerVariant struct {
	name         string
	minFields    int
	kesselEvents bool
	parse        func([]string, *StatusRecord) error
	register     func(*StatusRecord)
}

var controllerVariants = map[string]controllerVariant{
	variantSMSV5: {
		name:         variantSMSV5,
		minFields:    48,
		kesselEvents: true,
		parse:        parseStatusRecord,
		register:     registerStatusRecord,
	},
	variantHSV15: {
		name:         variantHSV15,
		minFields:    19,
		kesselEvents: false,
		parse:        parseHSV15StatusRecord,
		register:     registerHSV15StatusRecord,
	},
}

func selectVariant(name string) (controllerVariant, error) {
	variant, ok := controllerVariants[name]
	if !ok {
		return controllerVariant{}, fmt.Errorf("unknown HARGASSNER_VARIANT %q (supported: %s, %s)", name, variantSMSV5, variantHSV15)
	}
	return variant, nil
}

// parseHSV15StatusRecord parses the HSV15-family layout used by the Pellets
// Classic. Only the documented/confirmed tokens are bound; see the README.
func parseHSV15StatusRecord(fields []string, record *StatusRecord) error {
	if len(fields) < 19 {
		return fmt.Errorf("not enough fields")
	}

	parseField(fields, 1, &record.Kesselzustand)
	parseField(fields, 2, &record.O2InExhaustGas)
	parseField(fields, 3, &record.BoilerTemperature)
	parseField(fields, 4, &record.ExhaustGasTemperature)
	parseField(fields, 5, &record.CurrentOutdoorTemperature)
	parseField(fields, 6, &record.AverageOutdoorTemperature)
	parseField(fields, 7, &record.FlowTemperatureCircuit1)
	parseField(fields, 9, &record.FlowTemperatureCircuit1Set)
	parseField(fields, 11, &record.BoilerTemperature1)
	parseField(fields, 13, &record.FeedRate)
	parseField(fields, 14, &record.BoilerSetTemperature)
	// The HSV15 document gives the feed-screw current in mA; the property
	// unit is A.
	parseField(fields, 17, &record.MotorCurrentFeedScrew, 0.001)
	parseField(fields, 18, &record.MotorCurrentRoomDischarge)

	return nil
}

func registerHSV15StatusRecord(r *StatusRecord) {
	registerStatusField(&r.Kesselzustand, nodeProcessWerte, "prozesswerte")
	registerStatusField(&r.O2InExhaustGas, nodeProcessWerte, "prozesswerte")
	registerStatusField(&r.BoilerTemperature, nodeProcessWerte, "prozesswerte")
	registerStatusField(&r.ExhaustGasTemperature, nodeProcessWerte, "prozesswerte")
	registerStatusField(&r.CurrentOutdoorTemperature, nodeProcessWerte, "prozesswerte")
	registerStatusField(&r.AverageOutdoorTemperature, nodeProcessWerte, "prozesswerte")
	registerStatusField(&r.FlowTemperatureCircuit1, nodeHeizkreis1, "heizkreis1")
	registerStatusField(&r.FlowTemperatureCircuit1Set, nodeHeizkreis1, "heizkreis1")
	registerStatusField(&r.BoilerTemperature1, nodeProcessWerte, "prozesswerte")
	registerStatusField(&r.FeedRate, nodeProcessWerte, "prozesswerte")
	registerStatusField(&r.BoilerSetTemperature, nodeProcessWerte, "prozesswerte")
	registerStatusField(&r.MotorCurrentFeedScrew, nodeProcessWerte, "prozesswerte")
	registerStatusField(&r.MotorCurrentRoomDischarge, nodeProcessWerte, "prozesswerte")
}
