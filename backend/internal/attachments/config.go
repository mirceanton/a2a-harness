package attachments

import (
	"fmt"
	"strconv"
	"time"

	"github.com/mirceanton/a2a-harness/backend/internal/config"
)

const maxSingleUpload = 5_000_000_000 // B2's single-PUT limit.

func loadConfig() (Config, error) {
	bucket, err := config.String("S3_BUCKET")
	if err != nil || bucket == "" {
		return Config{}, err
	}
	endpoint, err := config.String("S3_ENDPOINT")
	if err != nil || endpoint == "" {
		return Config{}, err
	}
	s3 := S3Config{Endpoint: endpoint, Bucket: bucket, PathStyle: true}
	for _, field := range []struct {
		name string
		dest *string
	}{
		{"S3_REGION", &s3.Region},
		{"S3_ACCESS_KEY", &s3.AccessKey},
		{"S3_SECRET_KEY", &s3.SecretKey},
	} {
		value, err := config.String(field.name)
		if err != nil {
			return Config{}, err
		}
		if value == "" {
			return Config{}, fmt.Errorf("HARNESS_%s is required when attachments are enabled", field.name)
		}
		*field.dest = value
	}
	if value, err := config.String("S3_PATH_STYLE"); err != nil {
		return Config{}, err
	} else if value != "" {
		if s3.PathStyle, err = strconv.ParseBool(value); err != nil {
			return Config{}, fmt.Errorf("HARNESS_S3_PATH_STYLE must be boolean")
		}
	}
	var cfg Config
	for _, field := range []struct {
		name string
		dest *int64
	}{
		{"S3_INLINE_LIMIT_BYTES", &cfg.InlineLimit},
		{"S3_UPLOAD_LIMIT_BYTES", &cfg.MaxSizeBytes},
	} {
		value, err := config.String(field.name)
		if err != nil {
			return Config{}, err
		}
		if value != "" {
			size, err := strconv.ParseInt(value, 10, 64)
			if err != nil || size <= 0 || size > maxSingleUpload {
				return Config{}, fmt.Errorf("HARNESS_%s must be between 1 and %d bytes", field.name, maxSingleUpload)
			}
			*field.dest = size
		}
	}
	if value, err := config.String("S3_PRESIGN_TTL"); err != nil {
		return Config{}, err
	} else if value != "" {
		cfg.PresignTTL, err = time.ParseDuration(value)
		if err != nil || cfg.PresignTTL < time.Second || cfg.PresignTTL > 7*24*time.Hour {
			return Config{}, fmt.Errorf("HARNESS_S3_PRESIGN_TTL must be a duration between 1s and 168h")
		}
	}
	cfg.Store, err = NewS3Store(s3)
	return cfg, err
}
