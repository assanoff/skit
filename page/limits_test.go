package page

import (
	"testing"

	"github.com/matryer/is"
)

// Limits sets the page sizes of a service for Parse, New and NewCursor alike
// (the defaults and the message of an error are in ExampleLimits).
func TestLimits(t *testing.T) {
	is := is.New(t)
	l := Limits{DefaultRows: 50, MaxRows: 500}

	pg, err := l.Parse("2", "500")
	is.NoErr(err)
	is.Equal(pg.Offset(), 500)
	_, err = l.Parse("1", "501")
	is.True(err != nil)

	is.Equal(l.New(1, 0).RowsPerPage(), 50)
	is.Equal(l.NewCursor("", 1000).Limit(), 500)
}

// A field of zero or less takes the default of the package, and a default
// above the max is cut to it.
func TestLimitsDefaults(t *testing.T) {
	is := is.New(t)
	is.Equal(Limits{DefaultRows: -1, MaxRows: -1}.New(1, 1000).RowsPerPage(), MaxRowsPerPage)
	is.Equal(Limits{MaxRows: 5}.New(1, 0).RowsPerPage(), 5)
}
