package browsercontrol

import (
	"context"
	"errors"
	"regexp"
	"strings"
)

var scriptIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)

func (s *Service) OpenProviderLogin(ctx context.Context, input OpenProviderLoginRequest) (OpenProviderLoginResult, error) {
	release, err := s.acquireOperations(ctx, false)
	if err != nil {
		return OpenProviderLoginResult{}, err
	}
	defer release()

	input.TaskID = strings.TrimSpace(input.TaskID)
	input.Provider = strings.TrimSpace(input.Provider)
	if input.ProfileID != "" && input.ProfileID != s.profileID || input.TaskID == "" ||
		!scriptIDPattern.MatchString(input.Provider) || input.WaitTimeoutMS < 0 ||
		input.WaitTimeoutMS > maxRuntimeWaitTimeout.Milliseconds() {
		return OpenProviderLoginResult{}, newError(CodeInvalidRequest, false, errors.New("browser login input is invalid"))
	}
	if s.client == nil {
		return OpenProviderLoginResult{}, newError(CodeControllerUnavailable, true, errors.New("browser controller client is unavailable"))
	}
	s.mu.RLock()
	active := s.active
	s.mu.RUnlock()
	if active != nil {
		return OpenProviderLoginResult{}, newError(CodeBusy, true, errors.New("browser profile already has an active runtime session"))
	}
	input.ProfileID = s.profileID
	return s.client.OpenProviderLogin(ctx, input)
}
