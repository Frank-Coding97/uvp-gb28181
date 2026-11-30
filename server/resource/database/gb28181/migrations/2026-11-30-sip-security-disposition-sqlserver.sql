IF COL_LENGTH(N'dbo.gb_sip_security_event', N'disposition') IS NULL ALTER TABLE [dbo].[gb_sip_security_event] ADD [disposition] NVARCHAR(32) NULL;
