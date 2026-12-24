// Copyright (c) CurioSwitch (choko@curioswitch.org)
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"github.com/curioswitch/go-curiostack/config"

	commonconfig "github.com/curioswitch/cookchat/common/config"
)

type Config struct {
	config.Common
	commonconfig.CookChat
}
