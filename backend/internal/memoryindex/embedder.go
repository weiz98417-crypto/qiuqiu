package memoryindex

import (
	"context"

	"qiuqiu/internal/modelgateway"
)

type gatewayEmbedder struct {
	gateway *modelgateway.Gateway
}

// NewGatewayEmbedder adapts the modelgateway embedding role to the
// memoryindex.Embedder surface.
func NewGatewayEmbedder(gateway *modelgateway.Gateway) Embedder {
	if gateway == nil {
		return nil
	}
	return &gatewayEmbedder{gateway: gateway}
}

func (embedder *gatewayEmbedder) Configured() bool {
	return embedder != nil && embedder.gateway != nil && embedder.gateway.EmbeddingConfigured()
}

func (embedder *gatewayEmbedder) Model() string {
	if embedder == nil || embedder.gateway == nil {
		return ""
	}
	return embedder.gateway.EmbeddingModel()
}

func (embedder *gatewayEmbedder) EmbedBatch(ctx context.Context, inputs []string) ([]EmbedResult, error) {
	results, err := embedder.gateway.EmbedBatch(ctx, inputs)
	if err != nil {
		return nil, err
	}
	converted := make([]EmbedResult, len(results))
	for index, result := range results {
		converted[index] = EmbedResult{Vector: result.Vector, Model: result.Model, Dimensions: result.Dimensions}
	}
	return converted, nil
}
