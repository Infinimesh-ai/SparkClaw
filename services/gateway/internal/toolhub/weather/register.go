// Package weather is the weather tool domain: the dedicated Info weather
// lookup and the weather card renderer.
package weather

import (
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/core"
)

// Register declares the weather tools with the hub.
func Register(registrar core.Registrar) {
	registrar.Register(core.Tool{Definition: weatherLookupDefinition(), Registration: weatherLookupRegistration()})
	registrar.Register(core.Tool{Definition: weatherRenderDefinition(), Registration: weatherRenderRegistration()})
}

func weatherLookupRegistration() core.Registration {
	registration := core.WorkflowRegistration(core.Registration{Run: core.CtxArgsSessionRun(lookupWeather)}, app.ToolCapabilityInfoQuestion,
		map[string]string{app.CapabilityQualifierProvider: app.CapabilityProviderInfo}, app.OutcomeAdapterWeatherPayload,
		"Read normalized metric weather for one bound city from the dedicated Infinimesh Info weather endpoint.",
		"Use only as the lookup stage of browser.weather.",
		"Do not use generic Info query/search, rewrite the city, request non-metric units, or synthesize weather values.", app.ToolEffectExternalRead)
	registration.OperatorControls = []app.OperatorControl{app.OperatorControlWebAccess}
	return registration
}

func weatherRenderRegistration() core.Registration {
	registration := core.WorkflowRegistration(
		core.Registration{Run: core.CtxArgsSessionRun(renderWeatherCard)}, app.ToolCapabilityWeatherRender,
		nil, app.OutcomeAdapterWeatherCard,
		"Render one validated weather payload into a persisted PNG card.",
		"Use only after the browser.weather workflow has produced a weather payload reference.",
		"Do not perform weather lookup or accept model-authored weather fields.", app.ToolEffectWorkspaceWrite,
	)
	registration.Directory.OutputKinds = []app.OutputKind{app.OutputKindImage}
	registration.OperatorControls = []app.OperatorControl{}
	return registration
}
