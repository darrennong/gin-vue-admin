package rs232

import api "github.com/flipped-aurora/gin-vue-admin/server/api/v1"

type RouterGroup struct {
	RelayRouter
}

var relayApi = api.ApiGroupApp.RS232ApiGroup.RelayApi
