package config

import (
	"fmt"
	"reflect"

	"github.com/QuantumNous/new-api/common"
	"github.com/jinzhu/copier"
)

// cloneConfigForSnapshot 为配置对象生成独立副本。切片、map、指针都必须是新对象，
// 否则配置更新时会改到已经被请求读取的快照。
func cloneConfigForSnapshot(src interface{}) (interface{}, error) {
	if src == nil {
		return nil, fmt.Errorf("config snapshot source is nil")
	}
	typ := reflect.TypeOf(src)
	if typ.Kind() != reflect.Ptr || typ.Elem().Kind() != reflect.Struct {
		return nil, fmt.Errorf("config snapshot source must be pointer to struct, got %T", src)
	}
	dst := reflect.New(typ.Elem()).Interface()
	if err := copier.CopyWithOption(dst, src, copier.Option{DeepCopy: true, IgnoreEmpty: true}); err != nil {
		return nil, err
	}
	return dst, nil
}

// RegisterSnapshot 为指定配置模块建立快照。迁移该模块的 getter 后，热路径读取
// 快照即可，不再直接读配置更新过程中会被原地改写的包级结构体。
func (cm *ConfigManager) RegisterSnapshot(name string) {
	cm.mutex.Lock()
	defer cm.mutex.Unlock()
	cfg, ok := cm.configs[name]
	if !ok {
		common.SysError("config snapshot registration failed: unknown config " + name)
		return
	}
	snapshot, err := cloneConfigForSnapshot(cfg)
	if err != nil {
		common.SysError("config snapshot registration failed: " + name + ": " + err.Error())
		return
	}
	cm.snapshots[name] = snapshot
}

// refreshSnapshotLocked 刷新已经启用的快照；未迁移的配置不会被额外深拷贝。
// 调用方必须持有 cm.mutex 写锁。
func (cm *ConfigManager) refreshSnapshotLocked(name string, cfg interface{}) {
	if _, enabled := cm.snapshots[name]; !enabled {
		return
	}
	snapshot, err := cloneConfigForSnapshot(cfg)
	if err != nil {
		common.SysError("config snapshot refresh failed: " + name + ": " + err.Error())
		delete(cm.snapshots, name)
		return
	}
	cm.snapshots[name] = snapshot
}

// UpdateFromMap 在配置管理器锁内更新一个已注册模块并刷新其快照。
// found=false 表示该模块未注册（调用方应继续走旧配置分支）。
func (cm *ConfigManager) UpdateFromMap(name string, updates map[string]string) (found bool, err error) {
	cm.mutex.Lock()
	defer cm.mutex.Unlock()
	cfg, ok := cm.configs[name]
	if !ok {
		return false, nil
	}
	if err := updateConfigFromMap(cfg, updates); err != nil {
		return true, err
	}
	cm.refreshSnapshotLocked(name, cfg)
	return true, nil
}

// snapshotValue 返回已启用的快照；未迁移的配置退回当前对象，保持旧行为。
func (cm *ConfigManager) snapshotValue(name string) interface{} {
	cm.mutex.RLock()
	defer cm.mutex.RUnlock()
	if snapshot, ok := cm.snapshots[name]; ok && snapshot != nil {
		return snapshot
	}
	return cm.configs[name]
}

// GetSnapshot 返回指定配置模块的不可变快照指针。调用方不得修改返回对象；
// 需要修改时走配置管理器或专门的 setter。
func GetSnapshot[T any](name string) *T {
	value := GlobalConfig.snapshotValue(name)
	if value == nil {
		return nil
	}
	result, _ := value.(*T)
	return result
}
