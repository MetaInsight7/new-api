package ratio_setting

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/types"
)

const DefaultCacheTokenFactor = 1.0

var groupCacheTokenFactorMap = types.NewRWMap[string, float64]()

func GetGroupCacheTokenFactor(group string) float64 {
	factor, ok := LookupGroupCacheTokenFactor(group)
	if !ok {
		return DefaultCacheTokenFactor
	}
	return factor
}

func LookupGroupCacheTokenFactor(group string) (float64, bool) {
	return groupCacheTokenFactorMap.Get(group)
}

func GetGroupCacheTokenFactorCopy() map[string]float64 {
	return groupCacheTokenFactorMap.ReadAll()
}

func GroupCacheTokenFactor2JSONString() string {
	return groupCacheTokenFactorMap.MarshalJSONString()
}

func UpdateGroupCacheTokenFactorByJSONString(jsonStr string) error {
	if err := CheckGroupCacheTokenFactor(jsonStr); err != nil {
		return err
	}
	return types.LoadFromJsonString(groupCacheTokenFactorMap, jsonStr)
}

func CheckGroupCacheTokenFactor(jsonStr string) error {
	factors := make(map[string]float64)
	if err := common.UnmarshalJsonStr(jsonStr, &factors); err != nil {
		return err
	}
	for group, factor := range factors {
		if strings.TrimSpace(group) == "" {
			return errors.New("cache token factor group name must not be empty")
		}
		if math.IsNaN(factor) || math.IsInf(factor, 0) || factor < 0 || factor > 1 {
			return fmt.Errorf("cache token factor must be between 0 and 1: %s", group)
		}
	}
	return nil
}
