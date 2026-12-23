package provider

import (
	"context"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/jianyuan/terraform-provider-sentry/internal/acctest"
)

func TestMain(m *testing.M) {
	// Unit tests and sweepers must not create the shared fixtures.
	if os.Getenv(resource.EnvTfAcc) != "" {
		ctx := context.Background()
		acctest.SetupShared(ctx)
		defer acctest.TeardownShared(ctx)
	}

	resource.TestMain(m)
}
