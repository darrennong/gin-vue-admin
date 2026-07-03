package rs232

import "github.com/gin-gonic/gin"

type RelayRouter struct{}

func (r *RelayRouter) InitRelayRouter(Router *gin.RouterGroup) {
	rs232Router := Router.Group("rs232")
	{
		rs232Router.GET("relay/status", relayApi.Status)
		rs232Router.POST("relay/start", relayApi.Start)
		rs232Router.POST("relay/stop", relayApi.Stop)
		rs232Router.POST("upgrade/bin", relayApi.SaveDirectUpgradeBin)
		rs232Router.POST("upgrade/cancel", relayApi.CancelDirectUpgrade)
	}
}
