package shop

type Notifier interface{ Notify(message string) }

type Email struct{}
type SMS struct{}

func (Email) Notify(message string) {}
func (SMS) Notify(message string)   {}

// Announce cannot know which Notify runs.
func Announce(n Notifier) { n.Notify("paid") }
