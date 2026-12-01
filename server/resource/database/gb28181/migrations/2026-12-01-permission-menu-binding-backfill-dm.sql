-- 存量库「接口↔菜单」挂载补齐（幂等，只补不删）。
--
-- 背景：这批接口在 sys_api 里登记了、seeds 里也有，但 sys_menu_api 缺挂载。
-- 后果不是"少个按钮"：角色管理里根本勾不到它 ⇒ 接口永远拿不到 casbin 授权；
-- 更要命的是「保存角色菜单」会先把该角色策略全删再按菜单重算，
-- 所以这些接口的授权连手工补的都留不住。2026-12-01 线上就是这么坏的：
-- 超管进设备列表（固件升级下拉）报 403 firmware-repository，
-- 进国标服务配置报 403 sip/service-config，而操作日志里没有任何人改过菜单。
--
-- down 是 no-op（见同前缀 -down.sql）：被补的映射本来就在 seeds 基线里，
-- 按清单硬删会把新装库的基线映射一起删掉。

-- 1) 补齐「接口 ↔ 菜单」挂载
INSERT INTO sys_menu_api (menu_id, api_id)
SELECT v.menu_id, a.id
FROM (
      SELECT 140369 menu_id,'/api/gb28181/sip/service-config' path,'GET' method
      UNION ALL SELECT 140369,'/api/gb28181/sip/service-config','PUT'
      UNION ALL SELECT 140600,'/api/gb28181/device-mgmt/firmware-repository','GET'
      UNION ALL SELECT 140600,'/api/gb28181/device-mgmt/firmware-repository','POST'
      UNION ALL SELECT 140600,'/api/gb28181/device-mgmt/firmware-repository/:id','GET'
      UNION ALL SELECT 140600,'/api/gb28181/device-mgmt/firmware-repository/:id','DELETE'
      UNION ALL SELECT 140600,'/api/gb28181/device-mgmt/firmware-repository/:id/download-link','POST'
      UNION ALL SELECT 140600,'/api/gb28181/device-mgmt/firmware-repository/:id/status','PATCH'
      UNION ALL SELECT 140446,'/api/gb28181/device-mgmt/device/:id/catalog/refresh/:operationId','GET'
      UNION ALL SELECT 140388,'/api/gb28181/zlm/sessions/network','GET'
      UNION ALL SELECT 140388,'/api/gb28181/zlm/sessions/viewers','GET'
      UNION ALL SELECT 140378,'/api/gb28181/cascade/platforms/:id/disable','POST'
      UNION ALL SELECT 1003,'/api/sysMenu/:id','GET'
      UNION ALL SELECT 1002,'/api/sysRole/:id','GET'
      UNION ALL SELECT 1002,'/api/sysRole/list','GET'
      UNION ALL SELECT 140245,'/api/sysParam/list','GET'
      UNION ALL SELECT 140245,'/api/sysParam/:id','GET'
      UNION ALL SELECT 140245,'/api/sysParam/getByCode/:code','GET'
) v
JOIN sys_api a ON a.path = v.path AND a.method = v.method AND a.deleted_at IS NULL
WHERE NOT EXISTS (
    SELECT 1 FROM sys_menu_api ma WHERE ma.menu_id = v.menu_id AND ma.api_id = a.id
);

-- 2) 给「已经拥有该菜单」的角色补授权（只补不删，不动任何既有策略）
INSERT INTO sys_casbin_rule (ptype, v0, v1, v2, v3, v4, v5)
SELECT 'p', CONCAT('role_', rm.role_id), v.path, v.method, '*', '', ''
FROM (
      SELECT 140369 menu_id,'/api/gb28181/sip/service-config' path,'GET' method
      UNION ALL SELECT 140369,'/api/gb28181/sip/service-config','PUT'
      UNION ALL SELECT 140600,'/api/gb28181/device-mgmt/firmware-repository','GET'
      UNION ALL SELECT 140600,'/api/gb28181/device-mgmt/firmware-repository','POST'
      UNION ALL SELECT 140600,'/api/gb28181/device-mgmt/firmware-repository/:id','GET'
      UNION ALL SELECT 140600,'/api/gb28181/device-mgmt/firmware-repository/:id','DELETE'
      UNION ALL SELECT 140600,'/api/gb28181/device-mgmt/firmware-repository/:id/download-link','POST'
      UNION ALL SELECT 140600,'/api/gb28181/device-mgmt/firmware-repository/:id/status','PATCH'
      UNION ALL SELECT 140446,'/api/gb28181/device-mgmt/device/:id/catalog/refresh/:operationId','GET'
      UNION ALL SELECT 140388,'/api/gb28181/zlm/sessions/network','GET'
      UNION ALL SELECT 140388,'/api/gb28181/zlm/sessions/viewers','GET'
      UNION ALL SELECT 140378,'/api/gb28181/cascade/platforms/:id/disable','POST'
      UNION ALL SELECT 1003,'/api/sysMenu/:id','GET'
      UNION ALL SELECT 1002,'/api/sysRole/:id','GET'
      UNION ALL SELECT 1002,'/api/sysRole/list','GET'
      UNION ALL SELECT 140245,'/api/sysParam/list','GET'
      UNION ALL SELECT 140245,'/api/sysParam/:id','GET'
      UNION ALL SELECT 140245,'/api/sysParam/getByCode/:code','GET'
) v
JOIN sys_menu_api ma ON ma.menu_id = v.menu_id
JOIN sys_api a ON a.id = ma.api_id AND a.path = v.path AND a.method = v.method AND a.deleted_at IS NULL
JOIN sys_role_menu rm ON rm.menu_id = v.menu_id
WHERE NOT EXISTS (
    SELECT 1 FROM sys_casbin_rule r
    WHERE r.ptype = 'p' AND r.v0 = CONCAT('role_', rm.role_id) AND r.v1 = v.path AND r.v2 = v.method
);
