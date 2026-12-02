package keeperhub

import "time"

// SetRetryWaitForTest shortens the exponential backoff so retry tests run fast.
func SetRetryWaitForTest(c *Client, wait time.Duration) {
	c.inner.RetryWaitMin = wait
	c.inner.RetryWaitMax = wait
}
