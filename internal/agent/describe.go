package agent

import (
	"context"
	"errors"

	"harness/internal/llm"
)

// Describe turns the error of a run into a stable code and a sentence fit to
// show the job's owner. The sentence is fixed text chosen here: it never
// contains anything the provider, the model or a tool said.
func Describe(err error) (code, message string) {
	var stop *StopError
	var provider *llm.Error
	var described Describer
	switch {
	case errors.As(err, &described):
		return described.Describe()
	case errors.Is(err, context.Canceled):
		return "canceled", "The job was canceled."
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout", "The job took too long and was stopped."
	case errors.As(err, &stop):
		switch stop.Reason {
		case ReasonSteps:
			return string(stop.Reason), "The model did not finish within the step limit."
		case ReasonTokens:
			return string(stop.Reason), "The job reached its token limit."
		case ReasonOutput:
			return string(stop.Reason), "The model's answer was cut off at the output limit."
		case ReasonRefused:
			return string(stop.Reason), "The model declined to process this content."
		case ReasonContext:
			return string(stop.Reason), "The content does not fit the model's context window."
		}
	case errors.As(err, &provider):
		code = "provider_" + string(provider.Kind)
		switch provider.Kind {
		case llm.KindAuth:
			return code, "The provider rejected the API key."
		case llm.KindPermission:
			return code, "The API key is not allowed to use this model."
		case llm.KindBilling:
			return code, "The provider account is out of credit or quota."
		case llm.KindRateLimit:
			return code, "The provider's rate limit was reached. Try again later."
		case llm.KindUnavailable:
			return code, "The provider is overloaded or unavailable. Try again later."
		case llm.KindNotFound:
			return code, "The provider does not know this model ID."
		case llm.KindTooLarge:
			return code, "The request was larger than the model accepts."
		case llm.KindInvalid:
			return code, "The provider rejected the request."
		case llm.KindNetwork:
			return code, "The provider could not be reached."
		case llm.KindTimeout:
			return code, "The model's answer did not come within the time one call may take."
		case llm.KindProtocol:
			return code, "The provider sent a response that could not be read."
		}
	}
	return "internal", "Internal error."
}

// TooLong reports whether a run ended because one answer did not fit one
// call: the model's output was cut at its limit, or the call did not end
// within llm.CallTimeout. The same work asked for in smaller pieces may
// succeed.
func TooLong(err error) bool {
	var stop *StopError
	if errors.As(err, &stop) {
		return stop.Reason == ReasonOutput
	}
	var provider *llm.Error
	return errors.As(err, &provider) && provider.Kind == llm.KindTimeout
}

// Describer is an error that names its own code and sentence, such as the
// failure of a Delegate. Like Describe, it must answer with fixed text, never
// with anything the program it ran printed.
type Describer interface {
	error
	Describe() (code, message string)
}
