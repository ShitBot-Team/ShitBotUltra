//go:build !windows

package chromium

import "github.com/chromedp/chromedp"

func platformAllocatorOptions() []chromedp.ExecAllocatorOption {
	// Leave ModifyCmdFunc unset so chromedp applies platform defaults such as Linux Pdeathsig.
	return nil
}
