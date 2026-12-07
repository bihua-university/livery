package pages

import (
	s "github.com/egoist/mygo/style"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/ui/components"
)

// pageStyle is the look of a page's outer column.
var pageStyle = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Gap(12), s.MinHeight(0))

// toolbarStyle is the look of a page's row of controls above its content.
var toolbarStyle = s.Of(s.Gap(10), s.Wrap(true))

// live returns fn as a binding of the App's state: it runs again after the state changes.
func live[T any](a *app.App, fn func() T) func() T { return components.Live(a, fn) }
