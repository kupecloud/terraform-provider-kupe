package provider

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccJobDataSource(t *testing.T) {
	mock := newMockKupeAPI()
	defer mock.close()
	shrinkPollInterval(t)
	const addr = "data.kupe_job.test"
	read := testAccProviderConfig(mock.url()) + `
data "kupe_job" "test" {
    name="nightly-report"
}
`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: read, ExpectError: regexp.MustCompile(`job "nightly-report" not found`)},
			{Config: read, PreConfig: func() { mock.setState(func(m *mockKupeAPI) { m.jobReadsUnavailable = true }) },
				ExpectError: regexp.MustCompile(wrappedText(jobUnavailableMessage))},
			{Config: jobConfig(mock, jobFullSettings), PreConfig: func() { mock.setState(func(m *mockKupeAPI) { m.jobReadsUnavailable = false }) }},
			{Config: jobConfig(mock, jobFullSettings) + `
data "kupe_job" "test" {
    name=kupe_job.test.name
}
`, PreConfig: func() { mock.setState(func(m *mockKupeAPI) { m.jobsDisabled = true }) },
				Check: resource.ComposeAggregateTestCheckFunc(
					jobFullCheck(addr),
					resource.TestCheckNoResourceAttr(addr, "etag"),
					resource.TestCheckNoResourceAttr(addr, "timeouts"),
				)},
		},
	})
}
