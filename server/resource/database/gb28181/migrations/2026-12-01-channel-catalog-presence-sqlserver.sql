IF COL_LENGTH(N'dbo.gb_channel', N'catalog_present') IS NULL ALTER TABLE [dbo].[gb_channel] ADD [catalog_present] BIT NOT NULL CONSTRAINT [df_gb_channel_catalog_present] DEFAULT 1;
