package jobmodel

import "encoding/json"

// SpecificationVersion is the only template version this package reads and writes.
const SpecificationVersion = "jobtemplate-2023-09"

// ParameterType is the type of a job parameter.
type ParameterType string

// The parameter types of the supported subset.
const (
	ParameterString ParameterType = "STRING"
	ParameterInt    ParameterType = "INT"
	ParameterFloat  ParameterType = "FLOAT"
	ParameterPath   ParameterType = "PATH"
)

// ObjectType says whether a PATH parameter names a file or a directory.
type ObjectType string

// The object types of a PATH parameter.
const (
	ObjectFile      ObjectType = "FILE"
	ObjectDirectory ObjectType = "DIRECTORY"
)

// DataFlow says how a task uses the data a PATH parameter names.
type DataFlow string

// The data flows of a PATH parameter.
const (
	DataFlowNone  DataFlow = "NONE"
	DataFlowIn    DataFlow = "IN"
	DataFlowOut   DataFlow = "OUT"
	DataFlowInOut DataFlow = "INOUT"
)

// TaskParameterType is the type of a task parameter. Only INT is supported; CHUNK[INT] decodes
// so that Validate can refuse it with its JSON path.
type TaskParameterType string

// The task parameter types the model knows.
const (
	TaskParameterInt      TaskParameterType = "INT"
	TaskParameterChunkInt TaskParameterType = "CHUNK[INT]"
)

// CancelationMode says how a running action is stopped.
type CancelationMode string

// The cancelation modes.
const (
	CancelTerminate           CancelationMode = "TERMINATE"
	CancelNotifyThenTerminate CancelationMode = "NOTIFY_THEN_TERMINATE"
)

// Job is a farm-neutral job: the OpenJD jobtemplate-2023-09 subset of research R5. Optional
// fields are pointers or omitted empty slices, so that a round trip gives an equal value.
type Job struct {
	SpecificationVersion string                `json:"specificationVersion"`
	Name                 string                `json:"name"`
	Description          *string               `json:"description,omitempty"`
	Extensions           []string              `json:"extensions,omitempty"`
	Parameters           []ParameterDefinition `json:"parameterDefinitions,omitempty"`
	JobEnvironments      []Environment         `json:"jobEnvironments,omitempty"`
	Steps                []Step                `json:"steps"`
}

// ParameterDefinition declares one job parameter.
type ParameterDefinition struct {
	Name          string        `json:"name"`
	Type          ParameterType `json:"type"`
	Description   *string       `json:"description,omitempty"`
	Default       *Value        `json:"default,omitempty"`
	AllowedValues []Value       `json:"allowedValues,omitempty"`
	MinValue      *Value        `json:"minValue,omitempty"`
	MaxValue      *Value        `json:"maxValue,omitempty"`
	MinLength     *int          `json:"minLength,omitempty"`
	MaxLength     *int          `json:"maxLength,omitempty"`
	ObjectType    *ObjectType   `json:"objectType,omitempty"`
	DataFlow      *DataFlow     `json:"dataFlow,omitempty"`
}

// Step is one step of a job: a pre-step with one task, or the frame step with one task per frame.
type Step struct {
	Name             string            `json:"name"`
	Description      *string           `json:"description,omitempty"`
	Dependencies     []Dependency      `json:"dependencies,omitempty"`
	ParameterSpace   *ParameterSpace   `json:"parameterSpace,omitempty"`
	Script           StepScript        `json:"script"`
	StepEnvironments []Environment     `json:"stepEnvironments,omitempty"`
	HostRequirements *HostRequirements `json:"hostRequirements,omitempty"`
}

// Dependency names a step that must finish first.
type Dependency struct {
	DependsOn string `json:"dependsOn"`
}

// ParameterSpace holds the task parameters of a step.
type ParameterSpace struct {
	TaskParameterDefinitions []TaskParameter `json:"taskParameterDefinitions"`
}

// TaskParameter is one parameter of a step's tasks. Range is an IntRangeExpr or a format string
// that resolves to one. Chunks is kept only so that a CHUNK[INT] parameter round trips.
type TaskParameter struct {
	Name   string            `json:"name"`
	Type   TaskParameterType `json:"type"`
	Range  string            `json:"range"`
	Chunks json.RawMessage   `json:"chunks,omitempty"`
}

// StepScript is the script of a step.
type StepScript struct {
	Actions StepActions `json:"actions"`
}

// StepActions holds the actions of a step.
type StepActions struct {
	OnRun Action `json:"onRun"`
}

// Action is one command to run.
type Action struct {
	Command     string       `json:"command"`
	Args        []string     `json:"args,omitempty"`
	Timeout     *int         `json:"timeout,omitempty"`
	Cancelation *Cancelation `json:"cancelation,omitempty"`
}

// Cancelation says how an action is stopped.
type Cancelation struct {
	Mode                  CancelationMode `json:"mode"`
	NotifyPeriodInSeconds *int            `json:"notifyPeriodInSeconds,omitempty"`
}

// Environment is a job or step environment, written by farm adapters.
type Environment struct {
	Name        string             `json:"name"`
	Description *string            `json:"description,omitempty"`
	Script      *EnvironmentScript `json:"script,omitempty"`
	Variables   map[string]string  `json:"variables,omitempty"`
}

// EnvironmentScript is the script of an environment.
type EnvironmentScript struct {
	Actions EnvironmentActions `json:"actions"`
}

// EnvironmentActions holds the actions of an environment.
type EnvironmentActions struct {
	OnEnter *Action `json:"onEnter,omitempty"`
	OnExit  *Action `json:"onExit,omitempty"`
}

// HostRequirements are carried for farm adapters; the tool emits none.
type HostRequirements struct {
	Amounts    []AmountRequirement    `json:"amounts,omitempty"`
	Attributes []AttributeRequirement `json:"attributes,omitempty"`
}

// AmountRequirement asks for a quantity of a host resource.
type AmountRequirement struct {
	Name string   `json:"name"`
	Min  *float64 `json:"min,omitempty"`
	Max  *float64 `json:"max,omitempty"`
}

// AttributeRequirement asks for a host attribute value.
type AttributeRequirement struct {
	Name  string   `json:"name"`
	AnyOf []string `json:"anyOf,omitempty"`
	AllOf []string `json:"allOf,omitempty"`
}
