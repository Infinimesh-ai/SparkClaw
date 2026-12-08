package semanticrouting

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
)

//go:embed default_calibration.json
var defaultCalibrationJSON []byte

// Calibration bounds the routing calls. The routing decision itself has no
// thresholds: the model chooses route, clarify or no_route.
type Calibration struct {
	Revision          string `json:"revision"`
	DecisionTimeoutMS int    `json:"decision_timeout_ms"`
	SplitTimeoutMS    int    `json:"split_timeout_ms"`
	RoutingTimeoutMS  int    `json:"routing_timeout_ms"`
}

func DefaultCalibration() Calibration {
	var calibration Calibration
	decoder := json.NewDecoder(bytes.NewReader(defaultCalibrationJSON))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&calibration); err != nil {
		panic("invalid embedded semantic routing calibration: " + err.Error())
	}
	if err := calibration.Validate(); err != nil {
		panic("invalid embedded semantic routing calibration: " + err.Error())
	}
	return calibration
}

func (c Calibration) Validate() error {
	if c.Revision == "" {
		return errors.New("calibration revision is required")
	}
	if c.DecisionTimeoutMS < 1 || c.SplitTimeoutMS < 1 || c.RoutingTimeoutMS < 1 {
		return errors.New("calibration timeouts must be positive")
	}
	if c.DecisionTimeoutMS > c.RoutingTimeoutMS || c.SplitTimeoutMS > c.RoutingTimeoutMS {
		return errors.New("calibration call timeouts must fit the routing timeout")
	}
	return nil
}
