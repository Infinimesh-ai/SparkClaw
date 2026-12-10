// Package pptxvisual is the PPTX visual check domain: the fixed-renderer
// visual QA service, the qualified visual policy and report, and the bounded
// repair plan and its application. It runs the pptx_slide Python adapter
// through an AdapterRunner the hub injects, so it imports only toolhub/core.
package pptxvisual

import (
	"context"
)

// AdapterModule names a module of the pptx_slide Python adapter package.
type AdapterModule string

const (
	QAAdapterModule     AdapterModule = "visual_qa"
	RepairAdapterModule AdapterModule = "visual_repair"
)

// AdapterRunner runs one module of the pptx_slide Python adapter package.
// Adapter failures carry their code as a core.AdapterError.
type AdapterRunner func(ctx context.Context, module AdapterModule, request map[string]any) (map[string]any, error)
