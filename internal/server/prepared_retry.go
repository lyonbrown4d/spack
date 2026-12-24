package server

import (
	"github.com/gofiber/fiber/v3"
	"github.com/lyonbrown4d/spack/internal/resolver"
)

type preparedDeliveryOutcome struct {
	delivery     string
	servedResult *resolver.Result
	handled      bool
	err          error
}

func (o preparedDeliveryOutcome) values(defaultResult *resolver.Result) (string, *resolver.Result, error) {
	servedResult := o.servedResult
	if servedResult == nil && o.err == nil && o.delivery != "" {
		servedResult = defaultResult
	}
	return o.delivery, servedResult, o.err
}

func (r *assetDeliveryRuntime) retryPreparedArtifactMiss(
	c fiber.Ctx,
	request resolver.Request,
	response *preparedResponse,
) preparedDeliveryOutcome {
	if r.prepared == nil || response == nil || response.variant() == nil {
		return preparedDeliveryOutcome{}
	}
	if !r.prepared.DeleteVariantArtifact(c.Context(), response.filePath()) {
		return preparedDeliveryOutcome{}
	}
	next, ok := r.prepared.Resolve(newPreparedRequest(request, request.Format)).Get()
	if !ok || next.response == nil || next.response.filePath() == response.filePath() {
		return preparedDeliveryOutcome{}
	}
	for _, header := range preparedManagedResponseHeaders {
		c.Response().Header.Del(header)
	}
	delivery, servedResult, err := r.sendPreparedAsset(c, request, next)
	return preparedDeliveryOutcome{
		delivery:     delivery,
		servedResult: servedResult,
		handled:      true,
		err:          err,
	}
}
