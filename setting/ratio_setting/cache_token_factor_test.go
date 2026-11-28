package ratio_setting

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGroupCacheTokenFactor(t *testing.T) {
	original := GroupCacheTokenFactor2JSONString()
	t.Cleanup(func() {
		require.NoError(t, UpdateGroupCacheTokenFactorByJSONString(original))
	})

	require.NoError(t, UpdateGroupCacheTokenFactorByJSONString(`{"default":0.99,"vip":0}`))
	assert.Equal(t, 0.99, GetGroupCacheTokenFactor("default"))
	assert.Zero(t, GetGroupCacheTokenFactor("vip"))
	assert.Equal(t, 1.0, GetGroupCacheTokenFactor("missing"))
	assert.Equal(t, map[string]float64{"default": 0.99, "vip": 0}, GetGroupCacheTokenFactorCopy())
}

func TestCheckGroupCacheTokenFactor(t *testing.T) {
	require.NoError(t, CheckGroupCacheTokenFactor(`{"default":0,"vip":1}`))
	require.Error(t, CheckGroupCacheTokenFactor(`{"default":-0.01}`))
	require.Error(t, CheckGroupCacheTokenFactor(`{"default":1.01}`))
	require.Error(t, CheckGroupCacheTokenFactor(`{"":0.5}`))
	require.Error(t, CheckGroupCacheTokenFactor(`[]`))
}
