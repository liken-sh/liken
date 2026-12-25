package replica

// NewSite changes the site as a loss does that the copy finds while it runs.
func (c *Copy) NewSite(now, site int64) (Output, error) {
	return c.event(now, func() error {
		return c.update(func(u *update) error { return c.changeSite(u, site) })
	})
}
