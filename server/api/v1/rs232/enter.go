package rs232

import "github.com/flipped-aurora/gin-vue-admin/server/service"

type ApiGroup struct {
	RelayApi
}

var relayService = service.ServiceGroupApp.RS232ServiceGroup.RelayService
