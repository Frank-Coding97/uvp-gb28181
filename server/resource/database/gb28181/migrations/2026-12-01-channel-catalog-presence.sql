SET @ddl := IF((SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'gb_channel' AND COLUMN_NAME = 'catalog_present') = 0, 'ALTER TABLE `gb_channel` ADD COLUMN `catalog_present` TINYINT(1) NOT NULL DEFAULT 1 COMMENT ''设备当前目录是否包含此通道''', 'SELECT 1');
PREPARE catalog_presence_stmt FROM @ddl;
EXECUTE catalog_presence_stmt;
DEALLOCATE PREPARE catalog_presence_stmt;
