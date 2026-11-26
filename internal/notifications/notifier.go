package notifications

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/ashtik/ashtik-manager/internal/devices"
	"github.com/ashtik/ashtik-manager/internal/jobs"
	"github.com/ashtik/ashtik-manager/internal/settings"
)

// DeviceStatusChanged implements monitoring.Notifier.
func (s *Service) DeviceStatusChanged(ctx context.Context, d devices.Device, oldStatus, newStatus, detail string) {
	if !d.NotificationsEnabled {
		return
	}
	var typ, level string
	switch newStatus {
	case devices.StatusOffline:
		typ, level = TypeDeviceOffline, LevelWarning
	case devices.StatusOnline:
		typ, level = TypeDeviceOnline, LevelSuccess
	case devices.StatusAuthFailed:
		typ, level = TypeAuthFailed, LevelCritical
	case devices.StatusHostKeyChanged:
		typ, level = TypeHostKeyChanged, LevelCritical
	default:
		return // degraded/unknown are visible in the table, not notified
	}
	title, body := s.text(typ, map[string]string{
		"device": d.Name, "host": d.Host, "old": oldStatus, "new": newStatus, "detail": detail,
	})
	bucket := time.Now().Unix() / 600
	_, _, err := s.Publish(ctx, NewNotification{
		Level: level, Type: typ, Title: title, Body: body,
		DeviceID: d.ID,
		Params: map[string]any{
			"device": d.Name, "host": d.Host, "status": newStatus, "previous": oldStatus, "detail": detail,
		},
		DedupeKey: fmt.Sprintf("device:%s:%s:%d", d.ID, newStatus, bucket),
	})
	if err != nil {
		s.logger.Error("publish status notification", "error", err)
	}
}

// LowDisk implements monitoring.Notifier.
func (s *Service) LowDisk(ctx context.Context, d devices.Device, free, total int64) {
	if !d.NotificationsEnabled {
		return
	}
	title, body := s.text(TypeDiskLow, map[string]string{
		"device": d.Name, "free": formatBytes(free), "total": formatBytes(total),
	})
	bucket := time.Now().Unix() / 86400
	_, _, err := s.Publish(ctx, NewNotification{
		Level: LevelWarning, Type: TypeDiskLow, Title: title, Body: body, DeviceID: d.ID,
		Params:    map[string]any{"device": d.Name, "free": free, "total": total},
		DedupeKey: fmt.Sprintf("disk:%s:%d", d.ID, bucket),
	})
	if err != nil {
		s.logger.Error("publish disk notification", "error", err)
	}
}

// JobFinished implements jobs.Notifier.
func (s *Service) JobFinished(ctx context.Context, job jobs.Job) {
	if job.Status != jobs.StatusCompleted && job.Status != jobs.StatusFailed && job.Status != jobs.StatusRequiresAttention {
		return
	}
	deviceName, enabled, host := s.deviceMeta(ctx, job.DeviceID)
	if !enabled {
		return
	}
	var typ, level string
	switch job.Type {
	case jobs.TypeInstallRouterOS:
		if job.Status == jobs.StatusCompleted {
			typ, level = TypeUpdateCompleted, LevelSuccess
		} else {
			typ, level = TypeUpdateFailed, LevelCritical
		}
	case jobs.TypeUpgradeRouterBOOT:
		if job.Status == jobs.StatusCompleted {
			typ, level = TypeRouterbootDone, LevelSuccess
		} else {
			typ, level = TypeRouterbootFail, LevelCritical
		}
	case jobs.TypeCreateBackup:
		if job.Status == jobs.StatusCompleted {
			typ, level = TypeBackupCreated, LevelSuccess
		} else {
			typ, level = TypeBackupFailed, LevelWarning
		}
	case jobs.TypeRestoreBackup:
		if job.Status == jobs.StatusCompleted {
			typ, level = TypeRestoreDone, LevelSuccess
		} else {
			typ, level = TypeRestoreFail, LevelCritical
		}
	default:
		return
	}
	vars := map[string]string{
		"device": deviceName, "host": host, "status": job.Status,
		"error": job.Error, "version": stringParam(job.Payload, "target_version"),
	}
	title, body := s.text(typ, vars)
	_, _, err := s.Publish(ctx, NewNotification{
		Level: level, Type: typ, Title: title, Body: body,
		DeviceID: job.DeviceID, JobID: job.ID,
		Params: map[string]any{
			"device": deviceName, "host": host, "status": job.Status,
			"error": job.Error, "version": stringParam(job.Payload, "target_version"),
		},
	})
	if err != nil {
		s.logger.Error("publish job notification", "error", err)
	}
}

// QueuePaused implements jobs.Notifier.
func (s *Service) QueuePaused(ctx context.Context, reason string, job jobs.Job) {
	deviceName, _, _ := s.deviceMeta(ctx, job.DeviceID)
	title, body := s.text(TypeQueuePaused, map[string]string{
		"device": deviceName, "reason": reason,
	})
	_, _, err := s.Publish(ctx, NewNotification{
		Level: LevelCritical, Type: TypeQueuePaused, Title: title, Body: body,
		DeviceID: job.DeviceID, JobID: job.ID,
		Params:    map[string]any{"device": deviceName, "reason": reason},
		DedupeKey: fmt.Sprintf("queue-paused:%d", time.Now().Unix()/300),
	})
	if err != nil {
		s.logger.Error("publish queue notification", "error", err)
	}
}

// NotifyDeviceEvent publishes a device-related notification with localised text.
func (s *Service) NotifyDeviceEvent(ctx context.Context, typ, level string, d devices.Device, params map[string]any, dedupe string) {
	if !d.NotificationsEnabled {
		return
	}
	vars := map[string]string{"device": d.Name, "host": d.Host, "version": "", "channel": ""}
	for k, v := range params {
		if str, ok := v.(string); ok {
			vars[k] = str
		}
	}
	title, body := s.text(typ, vars)
	_, _, err := s.Publish(ctx, NewNotification{
		Level: level, Type: typ, Title: title, Body: body,
		DeviceID: d.ID, Params: params, DedupeKey: dedupe,
	})
	if err != nil {
		s.logger.Error("publish device notification", "error", err)
	}
}

func (s *Service) deviceMeta(ctx context.Context, id string) (name string, enabled bool, host string) {
	if id == "" {
		return "", true, ""
	}
	var notifications int
	err := s.db.QueryRowContext(ctx, `SELECT name, host, notifications_enabled FROM devices WHERE id = ?`, id).
		Scan(&name, &host, &notifications)
	if err != nil {
		return id, true, ""
	}
	return name, notifications != 0, host
}

func stringParam(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

func formatBytes(b int64) string {
	const (
		kib = 1024
		mib = 1024 * kib
		gib = 1024 * mib
	)
	switch {
	case b >= gib:
		return fmt.Sprintf("%.1f GiB", float64(b)/gib)
	case b >= mib:
		return fmt.Sprintf("%.1f MiB", float64(b)/mib)
	case b >= kib:
		return fmt.Sprintf("%.1f KiB", float64(b)/kib)
	}
	return fmt.Sprintf("%d B", b)
}

// text resolves localised title and body for a notification type.
func (s *Service) text(typ string, vars map[string]string) (string, string) {
	locale := s.settings.Get(settings.UILocale)
	if locale != "ru" {
		locale = "en"
	}
	msg, ok := messages[locale][typ]
	if !ok {
		msg = messages["en"][typ]
	}
	if msg.title == "" {
		msg = message{title: typ, body: typ}
	}
	return fill(msg.title, vars), fill(msg.body, vars)
}

type message struct {
	title string
	body  string
}

func fill(tpl string, vars map[string]string) string {
	pairs := make([]string, 0, len(vars)*2)
	for k, v := range vars {
		pairs = append(pairs, "{"+k+"}", v)
	}
	if len(pairs) == 0 {
		return tpl
	}
	return strings.NewReplacer(pairs...).Replace(tpl)
}

var messages = map[string]map[string]message{
	"en": {
		TypeDeviceOffline:   {title: "Device offline", body: "{device} ({host}) is not reachable."},
		TypeDeviceOnline:    {title: "Device back online", body: "{device} ({host}) is reachable again."},
		TypeAuthFailed:      {title: "SSH authentication failed", body: "Cannot log in to {device} ({host}). Check the device credentials."},
		TypeHostKeyChanged:  {title: "SSH host key changed", body: "The SSH host key of {device} ({host}) has changed. Operations are blocked until an administrator confirms the new key."},
		TypeUpdateAvailable: {title: "RouterOS update available", body: "{device}: version {version} is available."},
		TypeUpdateScheduled: {title: "Update scheduled", body: "{device}: update to {version} is scheduled."},
		TypeUpdateStarted:   {title: "Update started", body: "{device}: RouterOS update to {version} has started."},
		TypeUpdateCompleted: {title: "Update completed", body: "{device}: RouterOS update finished successfully."},
		TypeUpdateFailed:    {title: "Update failed", body: "{device}: RouterOS update failed. {error}"},
		TypeQueuePaused:     {title: "Update queue paused", body: "The update queue was paused: {reason}"},
		TypeRouterbootDone:  {title: "RouterBOOT updated", body: "{device}: RouterBOOT firmware has been updated."},
		TypeRouterbootFail:  {title: "RouterBOOT update failed", body: "{device}: RouterBOOT update failed. {error}"},
		TypeBackupCreated:   {title: "Backup created", body: "{device}: configuration backup completed."},
		TypeBackupFailed:    {title: "Backup failed", body: "{device}: backup failed. {error}"},
		TypeRestoreDone:     {title: "Configuration restored", body: "{device}: backup restored and the device rebooted."},
		TypeRestoreFail:     {title: "Restore failed", body: "{device}: restore failed. {error}"},
		TypeDiskLow:         {title: "Low disk space", body: "{device}: only {free} of {total} free."},
		TypeDeliveryFailed:  {title: "Notification delivery failed", body: "Channel {channel} could not deliver \"{event}\": {error}"},
		TypeTest:            {title: "Test notification", body: "AshTik Manager test notification."},
	},
	"ru": {
		TypeDeviceOffline:   {title: "Устройство недоступно", body: "{device} ({host}) не отвечает."},
		TypeDeviceOnline:    {title: "Устройство снова доступно", body: "{device} ({host}) снова отвечает."},
		TypeAuthFailed:      {title: "Ошибка авторизации SSH", body: "Не удаётся войти на {device} ({host}). Проверьте учётные данные."},
		TypeHostKeyChanged:  {title: "Изменился SSH host key", body: "SSH host key устройства {device} ({host}) изменился. Операции заблокированы до подтверждения нового ключа администратором."},
		TypeUpdateAvailable: {title: "Доступно обновление RouterOS", body: "{device}: доступна версия {version}."},
		TypeUpdateScheduled: {title: "Обновление запланировано", body: "{device}: обновление до {version} запланировано."},
		TypeUpdateStarted:   {title: "Обновление началось", body: "{device}: начато обновление RouterOS до {version}."},
		TypeUpdateCompleted: {title: "Обновление завершено", body: "{device}: обновление RouterOS успешно завершено."},
		TypeUpdateFailed:    {title: "Ошибка обновления", body: "{device}: обновление RouterOS завершилось ошибкой. {error}"},
		TypeQueuePaused:     {title: "Очередь обновлений приостановлена", body: "Очередь обновлений приостановлена: {reason}"},
		TypeRouterbootDone:  {title: "RouterBOOT обновлён", body: "{device}: прошивка RouterBOOT обновлена."},
		TypeRouterbootFail:  {title: "Ошибка обновления RouterBOOT", body: "{device}: обновление RouterBOOT завершилось ошибкой. {error}"},
		TypeBackupCreated:   {title: "Резервная копия создана", body: "{device}: резервное копирование конфигурации завершено."},
		TypeBackupFailed:    {title: "Ошибка резервного копирования", body: "{device}: не удалось создать резервную копию. {error}"},
		TypeRestoreDone:     {title: "Конфигурация восстановлена", body: "{device}: резервная копия восстановлена, устройство перезагружено."},
		TypeRestoreFail:     {title: "Ошибка восстановления", body: "{device}: восстановление завершилось ошибкой. {error}"},
		TypeDiskLow:         {title: "Мало места на диске", body: "{device}: свободно {free} из {total}."},
		TypeDeliveryFailed:  {title: "Ошибка доставки уведомления", body: "Канал {channel} не смог доставить «{event}»: {error}"},
		TypeTest:            {title: "Тестовое уведомление", body: "Тестовое уведомление AshTik Manager."},
	},
}
