package server

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"strconv"

	"github.com/gofiber/fiber/v3"
	"github.com/lyonbrown4d/spack/internal/resolver"
	"github.com/lyonbrown4d/spack/internal/spackbundle"
	"github.com/samber/lo"
	"github.com/samber/oops"
)

var preparedManagedResponseHeaders = [...]string{
	fiber.HeaderContentType,
	fiber.HeaderContentLength,
	fiber.HeaderVary,
	fiber.HeaderETag,
	fiber.HeaderContentEncoding,
	fiber.HeaderLastModified,
	fiber.HeaderCacheControl,
	fiber.HeaderExpires,
}

func (r *assetDeliveryRuntime) sendPreparedAsset(
	c fiber.Ctx,
	request resolver.Request,
	selection preparedSelection,
) (string, *resolver.Result, error) {
	response := selection.response
	headerPlan := lo.Ternary(selection.explicitFormat, response.explicitHeaderPlan, response.headerPlan)

	headerPlan.ApplyForRange(c, request.RangeRequested)
	if shouldSendNotModified(c, request) {
		c.Status(fiber.StatusNotModified)
		return "", nil, nil
	}
	r.applyPreparedResourceHints(c, request, response)
	if c.Method() == fiber.MethodHead {
		c.Status(fiber.StatusOK)
		return "", nil, nil
	}

	if outcome := r.sendPreparedCachedAsset(c, request, response); outcome.handled {
		return outcome.values(preparedServedVariantResult(selection))
	}
	outcome := r.sendPreparedAssetFile(c, request, selection, headerPlan)
	return outcome.values(preparedServedVariantResult(selection))
}
func (r *assetDeliveryRuntime) sendPreparedCachedAsset(
	c fiber.Ctx,
	request resolver.Request,
	response *preparedResponse,
) preparedDeliveryOutcome {
	if response == nil || response.sendFile != nil || r.bodyCache == nil || request.RangeRequested || c.Method() == fiber.MethodHead {
		return preparedDeliveryOutcome{}
	}
	cacheRequest := buildMemoryCacheRequest(&response.result, request)
	if !r.bodyCache.ShouldServeRequest(cacheRequest) {
		return preparedDeliveryOutcome{}
	}

	entry, found, err := r.bodyCache.GetEntryForServeKey(
		response.bodyCacheIdentity(),
		response.filePath(),
		cacheRequest,
		nil,
		nil,
	)
	if err != nil {
		return r.handlePreparedCacheReadError(c, request, response, err)
	}

	delivery, sendErr := sendCachedResolvedAssetEntry(c, entry, found)
	return preparedDeliveryOutcome{
		delivery: delivery,
		handled:  true,
		err:      sendErr,
	}
}

func (r *assetDeliveryRuntime) handlePreparedCacheReadError(
	c fiber.Ctx,
	request resolver.Request,
	response *preparedResponse,
	cacheErr error,
) preparedDeliveryOutcome {
	if isMissingServerAsset(cacheErr) {
		if outcome := r.retryPreparedArtifactMiss(c, request, response); outcome.handled {
			return outcome
		}
	}
	if r.logger != nil {
		r.logger.Debug(
			"Prepared memory cache read failed; falling back to guarded file delivery",
			slog.String("path", response.filePath()),
			slog.Any("error", cacheErr),
		)
	}
	return preparedDeliveryOutcome{}
}
func preparedServedVariantResult(selection preparedSelection) *resolver.Result {
	if selection.response == nil {
		return nil
	}
	return selection.response.servedResult
}

func (r *assetDeliveryRuntime) sendPreparedAssetFile(
	c fiber.Ctx,
	request resolver.Request,
	selection preparedSelection,
	headerPlan preparedHeaderPlan,
) preparedDeliveryOutcome {
	response := selection.response
	if spackbundle.IsReference(response.filePath()) {
		return r.sendPreparedBundleAssetFile(c, request, response, headerPlan)
	}
	return r.sendPreparedLocalAssetFile(c, request, response, headerPlan)
}
func (r *assetDeliveryRuntime) sendPreparedLocalAssetFile(
	c fiber.Ctx,
	request resolver.Request,
	response *preparedResponse,
	headerPlan preparedHeaderPlan,
) preparedDeliveryOutcome {
	if !request.RangeRequested && response.sendFile != nil {
		return r.sendPreparedTrustedAssetStream(c, request, response)
	}
	if r.fileSources == nil {
		return preparedDeliveryOutcome{
			handled: true,
			err:     oops.Errorf("local file source is required for %s", response.filePath()),
		}
	}
	file, info, err := r.fileSources.OpenFile(response.filePath())
	if err != nil {
		if outcome := r.retryPreparedArtifactMiss(c, request, response); outcome.handled {
			return outcome
		}
		return preparedDeliveryOutcome{
			handled: true,
			err:     oops.Wrapf(err, "open prepared asset file"),
		}
	}
	if request.RangeRequested {
		delivery, rangeErr := sendPreparedLocalRange(c, file, info.Size(), headerPlan)
		return preparedDeliveryOutcome{delivery: delivery, handled: true, err: rangeErr}
	}
	headerPlan.ApplySendFileOverrides(c, false)
	if sendErr := sendServerStream(c, file, info.Size(), "send prepared asset file"); sendErr != nil {
		return preparedDeliveryOutcome{handled: true, err: sendErr}
	}
	return preparedDeliveryOutcome{delivery: deliveryPreparedFile, handled: true}
}
func (r *assetDeliveryRuntime) sendPreparedTrustedAssetStream(
	c fiber.Ctx,
	request resolver.Request,
	response *preparedResponse,
) preparedDeliveryOutcome {
	file, err := response.sendFile.root.Open(response.sendFile.path)
	if err != nil {
		return r.handlePreparedTrustedFileError(c, request, response, err, "open")
	}

	info, err := file.Stat()
	if err != nil {
		discardServerStream(file)
		return r.handlePreparedTrustedFileError(c, request, response, err, "stat")
	}
	if sendErr := sendServerStream(c, file, info.Size(), "send prepared trusted asset body"); sendErr != nil {
		return preparedDeliveryOutcome{handled: true, err: sendErr}
	}
	return preparedDeliveryOutcome{delivery: deliveryPreparedFile, handled: true}
}

func (r *assetDeliveryRuntime) handlePreparedTrustedFileError(
	c fiber.Ctx,
	request resolver.Request,
	response *preparedResponse,
	cause error,
	action string,
) preparedDeliveryOutcome {
	if errors.Is(cause, fs.ErrNotExist) {
		if outcome := r.retryPreparedArtifactMiss(c, request, response); outcome.handled {
			return outcome
		}
	}
	return preparedDeliveryOutcome{
		handled: true,
		err:     oops.Wrapf(cause, "%s prepared trusted asset file", action),
	}
}
func sendPreparedLocalRange(c fiber.Ctx, file io.ReaderAt, size int64, headerPlan preparedHeaderPlan) (string, error) {
	byteRange, disposition := resolveSingleByteRange(c, size)
	closer, hasCloser := file.(io.Closer)
	if disposition == singleByteRangeUnsupported {
		headerPlan.ApplySendFileOverrides(c, false)
		stream := sectionReadCloser{
			SectionReader: io.NewSectionReader(file, 0, size),
			closer:        closer,
		}
		if err := sendServerStream(c, stream, size, "send prepared asset file"); err != nil {
			return "", err
		}
		return deliveryPreparedFile, nil
	}
	if disposition != singleByteRangeSatisfiable {
		sendUnsatisfiedRange(c, size, headerPlan)
		if hasCloser {
			closePreparedReader(closer)
		}
		return deliverySendFileRange, nil
	}
	length := byteRange.End - byteRange.Start + 1
	c.Status(fiber.StatusPartialContent)
	c.Set(fiber.HeaderContentRange, fmt.Sprintf("bytes %d-%d/%d", byteRange.Start, byteRange.End, size))
	c.Set(fiber.HeaderContentLength, strconv.FormatInt(length, 10))
	headerPlan.ApplySendFileOverrides(c, true)
	stream := sectionReadCloser{
		SectionReader: io.NewSectionReader(file, byteRange.Start, length),
		closer:        closer,
	}
	if err := sendServerStream(c, stream, length, "send prepared ranged asset body"); err != nil {
		return "", err
	}
	return deliverySendFileRange, nil
}

func closePreparedReader(closer io.Closer) {
	if closer == nil {
		return
	}
	if err := closer.Close(); err != nil {
		return
	}
}

func (r *assetDeliveryRuntime) applyPreparedResourceHints(
	c fiber.Ctx,
	request resolver.Request,
	response *preparedResponse,
) {
	if !canApplyPreparedResourceHints(c, request, response) {
		return
	}
	links := response.resourceHints
	if links == nil || links.IsEmpty() {
		return
	}
	r.sendPreparedEarlyResourceHints(c, links)
	if response.resourceHintHeader != "" {
		c.Set(fiber.HeaderLink, response.resourceHintHeader)
	}
}

func canApplyPreparedResourceHints(c fiber.Ctx, request resolver.Request, response *preparedResponse) bool {
	return response != nil && c.Method() == fiber.MethodGet && !request.RangeRequested
}

func (r *assetDeliveryRuntime) sendPreparedEarlyResourceHints(c fiber.Ctx, links resourceHintLinks) {
	if r.resourceHints == nil || !r.resourceHints.EarlyHintsEnabled() {
		return
	}
	if err := r.sendEarlyResourceHints(c, links); err != nil && r.logger != nil {
		r.logger.Debug("Send early resource hints failed", slog.Any("error", err))
	}
}
