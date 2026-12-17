package domain

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestInputOriginReplacedBy(t *testing.T) {
	testCases := []struct {
		name   string
		origin InputOrigin
		source InputSource
		want   InputOrigin
	}{
		{
			name:   "零值来源只记录当前层",
			source: InputSourceRunnerDefault,
			want:   InputOrigin{Source: InputSourceRunnerDefault, Chain: []InputSource{InputSourceRunnerDefault}},
		},
		{
			name:   "单层来源被覆盖后标记覆盖",
			origin: InputOrigin{Source: InputSourceRunnerDefault},
			source: InputSourceTaskSnapshot,
			want: InputOrigin{Source: InputSourceTaskSnapshot, Overridden: true,
				Chain: []InputSource{InputSourceRunnerDefault, InputSourceTaskSnapshot}},
		},
		{
			name: "多层覆盖保留完整链",
			origin: InputOrigin{Source: InputSourceTaskSnapshot, Overridden: true,
				Chain: []InputSource{InputSourceRunnerDefault, InputSourceTaskSnapshot}},
			source: InputSourceRequestInput,
			want: InputOrigin{Source: InputSourceRequestInput, Overridden: true,
				Chain: []InputSource{InputSourceRunnerDefault, InputSourceTaskSnapshot, InputSourceRequestInput}},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			before := append([]InputSource(nil), tc.origin.Chain...)
			require.Equal(t, tc.want, tc.origin.ReplacedBy(tc.source))
			require.Equal(t, before, tc.origin.Chain)
		})
	}
}
