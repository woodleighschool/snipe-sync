package jamf

import "fmt"

type httpError int

func (e httpError) Error() string {
	return fmt.Sprintf("Jamf API returned HTTP %d", int(e))
}
