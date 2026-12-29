package store

import (
	"context"
	"fmt"
	"time"
)

const deliveryTimeout = 2 * time.Second

// SaveDelivery is only for the mock provider. A key that is already there stays
// as it is, so a repeated request delivers nothing.
func (s *Store) SaveDelivery(ctx context.Context, key, channel string) error {
	ctx, cancel := context.WithTimeout(ctx, deliveryTimeout)
	defer cancel()
	_, err := s.pool.Exec(ctx, "INSERT INTO mock_provider.deliveries (key, channel) VALUES ($1, $2) ON CONFLICT (key) DO NOTHING", key, channel)
	if err != nil {
		return fmt.Errorf("save delivery: %w", err)
	}
	return nil
}
