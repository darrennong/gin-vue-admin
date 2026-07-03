package rs232

import (
	"errors"
	"io"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	rs232Model "github.com/flipped-aurora/gin-vue-admin/server/model/rs232"
	rs232Service "github.com/flipped-aurora/gin-vue-admin/server/service/rs232"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

type RelayApi struct{}

const maxDirectUpgradeUploadSize = 16 * 1024 * 1024

func (a *RelayApi) Status(c *gin.Context) {
	response.OkWithData(relayService.Status(), c)
}

func (a *RelayApi) Start(c *gin.Context) {
	var req rs232Model.RelayConfig
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		response.FailWithMessage(err.Error(), c)
		return
	}
	status, err := relayService.Start(req)
	if err != nil {
		global.GVA_LOG.Error("start rs232 relay failed", zap.Error(err))
		response.FailWithMessage(err.Error(), c)
		return
	}
	response.OkWithData(status, c)
}

func (a *RelayApi) Stop(c *gin.Context) {
	response.OkWithData(relayService.Stop(), c)
}

func (a *RelayApi) SaveDirectUpgradeBin(c *gin.Context) {
	fileHeader, err := c.FormFile("file")
	if err != nil {
		response.FailWithMessage("请选择.bin升级文件: "+err.Error(), c)
		return
	}
	if fileHeader.Size <= 0 {
		response.FailWithMessage("升级文件为空", c)
		return
	}
	if fileHeader.Size > maxDirectUpgradeUploadSize {
		response.FailWithMessage("升级文件超过16MB限制", c)
		return
	}
	if !strings.HasSuffix(strings.ToLower(fileHeader.Filename), ".bin") {
		response.FailWithMessage("只支持上传.bin文件", c)
		return
	}

	file, err := fileHeader.Open()
	if err != nil {
		response.FailWithMessage(err.Error(), c)
		return
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, maxDirectUpgradeUploadSize+1))
	if err != nil {
		response.FailWithMessage(err.Error(), c)
		return
	}
	if len(data) > maxDirectUpgradeUploadSize {
		response.FailWithMessage("升级文件超过16MB限制", c)
		return
	}

	var options rs232Service.DirectUpgradeOptions
	if rawAddress := strings.TrimSpace(c.PostForm("address")); rawAddress != "" {
		address, err := strconv.ParseUint(rawAddress, 10, 8)
		if err != nil {
			response.FailWithMessage("主板地址必须是0-255之间的数字", c)
			return
		}
		options.Address = byte(address)
	}

	status, err := relayService.SaveDirectUpgradeBin(fileHeader.Filename, data, options)
	if err != nil {
		global.GVA_LOG.Error("save direct rs232 upgrade bin failed", zap.Error(err))
		response.FailWithMessage(err.Error(), c)
		return
	}
	response.OkWithData(status, c)
}

func (a *RelayApi) CancelDirectUpgrade(c *gin.Context) {
	response.OkWithData(relayService.CancelDirectUpgrade(), c)
}
