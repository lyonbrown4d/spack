package server

import (
	"strings"

	cxlist "github.com/arcgolabs/collectionx/list"
	"github.com/lyonbrown4d/spack/internal/config"
	contentcodingspec "github.com/lyonbrown4d/spack/internal/contentcoding/spec"
	"github.com/lyonbrown4d/spack/internal/media"
	"github.com/lyonbrown4d/spack/internal/requestpath"
	"github.com/lyonbrown4d/spack/internal/resolver"
	"github.com/samber/mo"
)

var preparedDefaultEncodings = contentcodingspec.DefaultNames()

type preparedRequest struct {
	resolver.Request
	RequestedFormat string
	CleanedPath     requestpath.Cleaned
}

func newPreparedRequest(request resolver.Request, requestedFormat string) preparedRequest {
	return preparedRequest{
		Request:         request,
		RequestedFormat: requestedFormat,
		CleanedPath:     requestpath.Clean(request.Path),
	}
}

type preparedSelection struct {
	response       *preparedResponse
	fallbackUsed   bool
	explicitFormat bool
}

type preparedRouteMatch struct {
	route        *preparedRoute
	fallbackUsed bool
}

func (s *preparedSnapshot) resolve(cfg config.Assets, request preparedRequest) mo.Option[preparedSelection] {
	match, ok := s.findRoute(cfg, request.CleanedPath).Get()
	if !ok || match.route == nil {
		return mo.None[preparedSelection]()
	}
	return mo.Some(match.route.selectResponse(request, match.fallbackUsed))
}

func (s *preparedSnapshot) findRoute(cfg config.Assets, requestPath requestpath.Cleaned) mo.Option[preparedRouteMatch] {
	if route, ok := s.findPrimaryRoute(cfg, requestPath).Get(); ok {
		return mo.Some(preparedRouteMatch{route: route})
	}

	if cfg.Fallback.On == config.FallbackOnNotFound && requestPath.AllowsEntryFallback {
		target := requestpath.Clean(cfg.Fallback.Target).Value
		if route, ok := s.routes.GetOption(target).Get(); ok {
			return mo.Some(preparedRouteMatch{route: route, fallbackUsed: true})
		}
	}
	return mo.None[preparedRouteMatch]()
}

func (s *preparedSnapshot) findPrimaryRoute(cfg config.Assets, requestPath requestpath.Cleaned) mo.Option[*preparedRoute] {
	if requestPath.Value == "" {
		return s.routes.GetOption(cfg.Entry)
	}
	if route, ok := s.routes.GetOption(requestPath.Value).Get(); ok {
		return mo.Some(route)
	}
	if !requestPath.AllowsEntryFallback {
		return mo.None[*preparedRoute]()
	}
	return mo.None[*preparedRoute]()
}

func (r *preparedRoute) selectResponse(request preparedRequest, fallbackUsed bool) preparedSelection {
	selection := preparedSelection{
		response:       r.identity,
		fallbackUsed:   fallbackUsed,
		explicitFormat: request.RequestedFormat != "",
	}

	if image := r.selectImageResponse(request); image != nil {
		selection.response = image
		return selection
	}
	if encoding := r.selectEncodingResponse(request); encoding != nil {
		selection.response = encoding
	}
	return selection
}

func (r *preparedRoute) selectImageResponse(request preparedRequest) *preparedResponse {
	if r.images == nil || r.images.IsEmpty() {
		return nil
	}

	asset := r.identity.asset()
	if asset == nil {
		return nil
	}

	if request.RequestedFormat != "" {
		return r.pickImageFormat(request.RequestedFormat, request.Width)
	}

	formats := resolver.PreferredImageFormats(request.Accept, request.RequestedFormat, asset.MediaType)
	if request.Width <= 0 && formats.Len() == 0 {
		return nil
	}
	if formats.IsEmpty() {
		formats = cxlist.NewList[string](media.ImageFormat(asset.MediaType))
	}

	var picked *preparedResponse
	formats.Range(func(_ int, format string) bool {
		picked = r.pickImageFormat(format, request.Width)
		return picked == nil
	})
	return picked
}

func (r *preparedRoute) pickImageFormat(format string, width int) *preparedResponse {
	responses, ok := r.images.GetOption(format).Get()
	if !ok || responses.IsEmpty() {
		return nil
	}
	if response := r.exactImageResponse(format, width); response != nil {
		return response
	}
	if width <= 0 {
		return pickZeroWidthImageResponse(responses)
	}
	return r.closestImageResponse(format, width)
}

func (r *preparedRoute) exactImageResponse(format string, width int) *preparedResponse {
	if r.imageWidths == nil {
		return nil
	}
	response, _ := r.imageWidths.GetOption(format, width).Get()
	return response
}

func (r *preparedRoute) closestImageResponse(format string, width int) *preparedResponse {
	if r.imagePicks == nil {
		return nil
	}
	picker, ok := r.imagePicks.GetOption(format).Get()
	if !ok {
		return nil
	}
	return picker.closest(width)
}
func (r *preparedRoute) selectEncodingResponse(request preparedRequest) *preparedResponse {
	if request.RangeRequested || r.encodings == nil || r.encodings.IsEmpty() {
		return nil
	}

	if response := r.selectSimpleEncodingResponse(request.AcceptEncoding); response != nil {
		return response
	}

	encodings := resolver.ParseAcceptEncodingNormalized(request.AcceptEncoding, preparedDefaultEncodings)
	if encodings.Len() == 0 {
		return nil
	}

	var picked *preparedResponse
	encodings.Range(func(_ int, encoding string) bool {
		if response, ok := r.encodings.GetOption(encoding).Get(); ok {
			picked = response
		}
		return picked == nil
	})
	return picked
}

func (r *preparedRoute) selectSimpleEncodingResponse(header string) *preparedResponse {
	if strings.TrimSpace(header) == "" || strings.ContainsAny(header, ";*") {
		return nil
	}

	var picked *preparedResponse
	preparedDefaultEncodings.Range(func(_ int, encoding string) bool {
		if !acceptEncodingContainsToken(header, encoding) {
			return true
		}
		if response, ok := r.encodings.GetOption(encoding).Get(); ok {
			picked = response
		}
		return picked == nil
	})
	return picked
}

func acceptEncodingContainsToken(header, token string) bool {
	remaining := header
	for {
		part, rest, found := strings.Cut(remaining, ",")
		if strings.EqualFold(strings.TrimSpace(part), token) {
			return true
		}
		if !found {
			return false
		}
		remaining = rest
	}
}

func pickZeroWidthImageResponse(responses *cxlist.List[*preparedResponse]) *preparedResponse {
	var picked *preparedResponse
	responses.Range(func(_ int, response *preparedResponse) bool {
		variant := response.variant()
		if variant == nil || variant.Width != 0 {
			return true
		}
		picked = response
		return false
	})
	return picked
}
