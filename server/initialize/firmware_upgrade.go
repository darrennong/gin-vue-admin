package initialize

import (
	"context"
	"errors"
	"strconv"
	"time"

	adapter "github.com/casbin/gorm-adapter/v3"
	"github.com/flipped-aurora/gin-vue-admin/server/global"
	sysModel "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type firmwareUpgradeAPI struct {
	Path        string
	Method      string
	Description string
}

var firmwareUpgradeMenu = sysModel.SysBaseMenu{
	ParentId:  0,
	Path:      "firmwareUpgrade",
	Name:      "firmwareUpgrade",
	Hidden:    false,
	Component: "view/rs232Monitor/index.vue",
	Sort:      4,
	Meta: sysModel.Meta{
		Title:     "固件升级",
		Icon:      "connection",
		KeepAlive: true,
	},
}

var firmwareUpgradeAPIs = []firmwareUpgradeAPI{
	{Path: "/rs232/relay/status", Method: "GET", Description: "获取固件升级转发状态"},
	{Path: "/rs232/relay/start", Method: "POST", Description: "启动固件升级RS232转发"},
	{Path: "/rs232/relay/stop", Method: "POST", Description: "停止固件升级RS232转发"},
	{Path: "/rs232/upgrade/bin", Method: "POST", Description: "保存BIN并等待KEY0自动升级"},
	{Path: "/rs232/upgrade/cancel", Method: "POST", Description: "取消直接升级"},
}

func EnsureFirmwareUpgradeMenu() {
	if global.GVA_DB == nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	db := global.GVA_DB.WithContext(ctx)
	menu, err := ensureFirmwareUpgradeMenu(db)
	if err != nil {
		global.GVA_LOG.Warn("ensure Firmware Upgrade menu failed", zap.Error(err))
		return
	}
	if err := grantFirmwareUpgradeMenu(db, menu.ID); err != nil {
		global.GVA_LOG.Warn("grant Firmware Upgrade menu failed", zap.Error(err))
	}
}

func FirmwareUpgradeAccess() {
	if global.GVA_DB == nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	db := global.GVA_DB.WithContext(ctx)
	for _, item := range firmwareUpgradeAPIs {
		api := sysModel.SysApi{
			Path:        item.Path,
			Method:      item.Method,
			ApiGroup:    "固件升级",
			Description: item.Description,
		}
		if err := db.Where("path = ? AND method = ?", api.Path, api.Method).FirstOrCreate(&api).Error; err != nil {
			global.GVA_LOG.Warn("ensure Firmware Upgrade api failed", zap.String("path", api.Path), zap.Error(err))
		}
	}

	for _, authority := range loadFirmwareUpgradeAuthorities(db) {
		for _, item := range firmwareUpgradeAPIs {
			rule := adapter.CasbinRule{
				Ptype: "p",
				V0:    strconv.Itoa(int(authority.AuthorityId)),
				V1:    item.Path,
				V2:    item.Method,
			}
			if err := db.Where(rule).FirstOrCreate(&rule).Error; err != nil {
				global.GVA_LOG.Warn("ensure Firmware Upgrade casbin rule failed",
					zap.Uint("authorityId", authority.AuthorityId),
					zap.String("path", item.Path),
					zap.Error(err),
				)
			}
		}
	}
}

func ensureFirmwareUpgradeMenu(db *gorm.DB) (sysModel.SysBaseMenu, error) {
	entity := firmwareUpgradeMenu
	var existing sysModel.SysBaseMenu
	err := db.Unscoped().Where("name = ?", entity.Name).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if err := db.Create(&entity).Error; err != nil {
			return entity, err
		}
		return entity, nil
	}
	if err != nil {
		return existing, err
	}

	updates := map[string]any{
		"parent_id":  entity.ParentId,
		"path":       entity.Path,
		"hidden":     entity.Hidden,
		"component":  entity.Component,
		"sort":       entity.Sort,
		"keep_alive": entity.KeepAlive,
		"title":      entity.Title,
		"icon":       entity.Icon,
	}
	if existing.DeletedAt.Valid {
		updates["deleted_at"] = nil
	}
	if err := db.Unscoped().Model(&sysModel.SysBaseMenu{}).Where("id = ?", existing.ID).Updates(updates).Error; err != nil {
		return existing, err
	}
	if err := db.First(&existing, "id = ?", existing.ID).Error; err != nil {
		return existing, err
	}
	return existing, nil
}

func grantFirmwareUpgradeMenu(db *gorm.DB, menuID uint) error {
	for _, authority := range loadFirmwareUpgradeAuthorities(db) {
		record := sysModel.SysAuthorityMenu{
			MenuId:      strconv.Itoa(int(menuID)),
			AuthorityId: strconv.Itoa(int(authority.AuthorityId)),
		}
		if err := db.Where(record).FirstOrCreate(&record).Error; err != nil {
			return err
		}
	}
	return nil
}

func loadFirmwareUpgradeAuthorities(db *gorm.DB) []sysModel.SysAuthority {
	var authorities []sysModel.SysAuthority
	if err := db.Select("authority_id").Find(&authorities).Error; err != nil {
		global.GVA_LOG.Warn("load authorities for Firmware Upgrade access failed", zap.Error(err))
		authorities = []sysModel.SysAuthority{{AuthorityId: 888}}
	}
	if len(authorities) == 0 {
		authorities = []sysModel.SysAuthority{{AuthorityId: 888}}
	}
	return authorities
}
