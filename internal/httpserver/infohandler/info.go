package infohandler

import (
	"fmt"
	"net/http"
	"time"

	"mediahub_oss/internal/httpserver/utils"
	"mediahub_oss/internal/media"
	repo "mediahub_oss/internal/repository"
)

func NewInfoHandler(
	version string,
	mc media.MediaConverter,
	oidcCfg OIDCConfig,
	oidcProvider AuthEndpointProvider,
	features FeaturesConfig,
) *InfoHandler {

	convertTo := make(map[string][]string)
	if mc != nil {
		for _, mt := range []repo.MediaType{repo.MediaTypeImage, repo.MediaTypeAudio, repo.MediaTypeVideo} {
			convertTo[mt.String()] = mc.GetOutputMimeTypes(mt)
		}
	}

	handler := &InfoHandler{
		Version:      version,
		StartTime:    time.Now(),
		ConversionTo: convertTo,
		OIDC:         oidcCfg,
		OIDCProvider: oidcProvider,
		Features:     features,
	}
	return handler
}

// HealthCheck is a simple public endpoint to confirm the server is running.
func (h *InfoHandler) HealthCheck(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	fmt.Fprintln(w, "OK")
}

// @Summary Get server info
// @Description Retrieves general information about the software, including version, uptime, and media tool availability.
// @Tags info
// @Produce json
// @Success 200 {object} InfoResponse "Returns general backend information"
// @Router /info [get]
func (h *InfoHandler) GetInfo(w http.ResponseWriter, r *http.Request) {
	// Calculate the duration since StartTime and round it to the nearest second for a cleaner output
	elapsed := time.Since(h.StartTime).Round(time.Second)

	oidcConfig := h.OIDC
	if oidcConfig.Enabled && h.OIDCProvider != nil {
		if authEndpoint, err := h.OIDCProvider.GetAuthEndpoint(r.Context()); err == nil && authEndpoint != "" {
			oidcConfig.AuthEndpoint = authEndpoint
		}
	}

	resp := InfoResponse{
		ServiceName:  "SWCD MediaHub-API",
		Version:      h.Version,
		Uptime:       elapsed.String(), // Returns format like "1h5m30s"
		ConversionTo: h.ConversionTo,
		OIDC:         oidcConfig,
		Features:     h.Features,
	}

	utils.RespondWithJSON(w, http.StatusOK, resp)
}
