package attachments

import (
	"github.com/mirceanton/a2a-harness/backend/internal/config"
)

func loadConfig() (Config, error) {
	var s3 S3Config
	for name, dst := range map[string]*string{
		"S3_ENDPOINT": &s3.Endpoint, "S3_BUCKET": &s3.Bucket, "S3_REGION": &s3.Region,
		"S3_ACCESS_KEY": &s3.AccessKey, "S3_SECRET_KEY": &s3.SecretKey,
	} {
		value, err := config.String(name)
		if err != nil {
			return Config{}, err
		}
		*dst = value
	}
	if s3.Endpoint == "" || s3.Bucket == "" {
		return Config{}, nil
	}
	ssl, err := config.String("S3_USE_SSL")
	if err != nil {
		return Config{}, err
	}
	pathStyle, err := config.String("S3_PATH_STYLE")
	if err != nil {
		return Config{}, err
	}
	s3.UseSSL, s3.PathStyle = ssl == "true", pathStyle == "true"
	store, err := NewS3Store(s3)
	if err != nil {
		return Config{}, err
	}
	return Config{Store: store}, nil
}
