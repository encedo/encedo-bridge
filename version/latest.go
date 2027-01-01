package version

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Project is the program's page; its releases are where a new version is looked up, and only when the
// person wants that.
const Project = "https://github.com/encedo/encedo-bridge"

// Page is where a version is downloaded.
func Page(number string) string { return Project + "/releases/tag/v" + number }

// Nothing but digits and dots gets through: the number goes into a notification, which on Windows is a
// script.
var released = regexp.MustCompile(`/releases/tag/v(\d{1,5}\.\d{1,5}\.\d{1,5})$`)

// Latest asks GitHub for the newest published release, neither a draft nor a pre-release. The answer is
// a redirect to its page.
func Latest(ctx context.Context) (string, error) { return latest(ctx, Project) }

func latest(ctx context.Context, project string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, project+"/releases/latest", nil)
	if err != nil {
		return "", err
	}
	c := http.Client{
		Timeout:       15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := c.Do(req)
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	m := released.FindStringSubmatch(resp.Header.Get("Location"))
	if m == nil {
		return "", fmt.Errorf("GitHub did not name a release (HTTP %d)", resp.StatusCode)
	}
	return m[1], nil
}

// Newer says whether a release is newer than this build.
func Newer(number string) bool { return newer(number, Number) }

func newer(a, b string) bool {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) && i < len(bs); i++ {
		x, _ := strconv.Atoi(as[i])
		y, _ := strconv.Atoi(bs[i])
		if x != y {
			return x > y
		}
	}
	return false
}
