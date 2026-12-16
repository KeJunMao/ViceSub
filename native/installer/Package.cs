using System;
using System.Collections.Generic;
using System.IO;
using System.IO.Compression;
using System.Reflection;
using System.Security.Cryptography;
using System.Text;
using System.Web.Script.Serialization;

namespace ViceSubNative
{
    sealed class Component
    {
        public string version { get; set; }
        public string game { get; set; }
        public string format { get; set; }
        public string sha256 { get; set; }
        public string settings { get; set; }

        public Version Number { get { return Version.Parse(version); } }

        public static Component Parse(string text, bool program)
        {
            var value = new JavaScriptSerializer().Deserialize<Component>(text);
            Version number;
            if (value == null || !Version.TryParse(value.version, out number) || number.Build < 0 ||
                (number.Revision < 0) != program || value.format != "VSNAT03" || value.game != "1.0.2.1" ||
                value.sha256 == null || value.sha256.Length != 64 ||
                (program && (value.settings == null || value.settings.Length != 64)))
                throw new InvalidDataException("版本记录无效，或不适用于 GTA VI 1.0.2.1。请使用匹配的完整包。");
            return value;
        }
    }

    sealed class Package : IDisposable
    {
        public const string Plugin = "ViceSubNative.asi";
        public const string Settings = "ViceSubNative/settings.ini";
        public const string Catalog = "ViceSubNative/catalog.vsc";
        public const string ProgramInfo = "ViceSubNative/program.json";
        public const string CatalogInfo = "ViceSubNative/catalog.json";
        public static readonly string[] Managed = { Catalog, CatalogInfo, Settings, Plugin, ProgramInfo };
        public readonly Component Program;
        public readonly Component Subtitles;
        readonly ZipArchive archive;

        public Package()
        {
            archive = new ZipArchive(File.OpenRead(Assembly.GetExecutingAssembly().Location), ZipArchiveMode.Read);
            try
            {
                if (archive.GetEntry(ProgramInfo) != null)
                    Program = Component.Parse(Read(ProgramInfo), true);
                if (archive.GetEntry(CatalogInfo) != null)
                    Subtitles = Component.Parse(Read(CatalogInfo), false);
                if (Program == null && Subtitles == null)
                    throw new InvalidDataException("安装包缺少版本记录。");
            }
            catch
            {
                archive.Dispose();
                throw;
            }
        }

        public void Dispose() { archive.Dispose(); }

        public string Title
        {
            get
            {
                if (Program == null) return "字幕更新包";
                return Subtitles == null ? "程序更新包" : "完整安装包";
            }
        }

        public string Action
        {
            get
            {
                if (Program == null) return "更新字幕";
                return Subtitles == null ? "更新程序" : "安装或升级";
            }
        }

        public string Description
        {
            get
            {
                if (Program == null) return "字幕 " + Subtitles.version + "    ·    保留程序和设置";
                if (Subtitles == null) return "程序 " + Program.version + "    ·    保留字幕和设置";
                return "程序 " + Program.version + "    ·    字幕 " + Subtitles.version + "    ·    保留已有设置";
            }
        }

        public string Read(string name)
        {
            using (var reader = new StreamReader(archive.GetEntry(name).Open(), Encoding.UTF8))
                return reader.ReadToEnd();
        }

        public static string Hash(string path)
        {
            using (var input = File.OpenRead(path))
            using (var algorithm = SHA256.Create())
                return BitConverter.ToString(algorithm.ComputeHash(input)).Replace("-", "").ToLowerInvariant();
        }

        public static Version Installed(string plugins, bool program)
        {
            var path = Installation.PathFor(plugins, program ? Plugin : Catalog);
            var receipt = Installation.PathFor(plugins, program ? ProgramInfo : CatalogInfo);
            if (!File.Exists(path)) return null;
            using (var file = File.OpenRead(path))
            using (var reader = new BinaryReader(file))
            {
                var magic = program ? "MZ" : "VSNAT03\0";
                if ((!program && file.Length < 40) || Encoding.ASCII.GetString(reader.ReadBytes(magic.Length)) != magic)
                    return null;
            }
            var hash = Hash(path);
            if (!program && hash == "714f0e9ffd5e481d4c857da8d57aa3c59eb6028522b72d55f84fd6cf30c33183")
                return new Version(2026, 12, 7, 1);
            if (program && !File.Exists(receipt) && new FileInfo(path).Length < 1024 * 1024 &&
                Encoding.ASCII.GetString(File.ReadAllBytes(path)).Contains("[ViceSubNative] ready version=0.3.1 "))
                return new Version(0, 3, 1);
            if (!File.Exists(receipt) || new FileInfo(receipt).Length > 4096) return null;
            try
            {
                var component = Component.Parse(File.ReadAllText(receipt), program);
                return component.sha256 == hash ? component.Number : null;
            }
            catch (ArgumentException) { return null; }
            catch (InvalidOperationException) { return null; }
            catch (InvalidDataException) { return null; }
        }

        void Extract(string stage, string name, string expected)
        {
            var file = archive.GetEntry(name);
            var limit = (name == Catalog ? 512L : 16L) * 1024 * 1024;
            if (file == null || file.Length > limit)
                throw new InvalidDataException("安装包缺少文件或文件大小异常，无法安装 " + name);
            var path = Path.Combine(stage, name);
            using (var input = file.Open())
            using (var output = File.Create(path))
            {
                var buffer = new byte[81920];
                long total = 0;
                int count;
                while ((count = input.Read(buffer, 0, buffer.Length)) > 0)
                {
                    total += count;
                    if (total > limit)
                        throw new InvalidDataException("安装包文件大小超出限制，无法安装 " + name);
                    output.Write(buffer, 0, count);
                }
            }
            if (expected != null && Hash(path) != expected)
                throw new InvalidDataException("安装包校验失败，请重新获取 " + name);
        }

        public string MissingComponent(Version installedProgram, Version installedCatalog)
        {
            if (Program == null && installedProgram == null)
                return "缺少兼容程序，请使用完整包或先修复程序。";
            if (Subtitles == null && installedCatalog == null)
                return "缺少兼容字幕，请使用完整包或先修复字幕。";
            return null;
        }

        public List<string> Prepare(string plugins, string stage)
        {
            var installedProgram = Installed(plugins, true);
            var installedCatalog = Installed(plugins, false);
            var missing = MissingComponent(installedProgram, installedCatalog);
            if (missing != null) throw new InvalidDataException(missing);
            var files = new List<string>();
            if (Subtitles != null && (installedCatalog == null || installedCatalog < Subtitles.Number))
            {
                Extract(stage, Catalog, Subtitles.sha256);
                Extract(stage, CatalogInfo, null);
                files.Add(Catalog);
                files.Add(CatalogInfo);
            }
            if (Program != null && (installedProgram == null || installedProgram <= Program.Number) &&
                !File.Exists(Installation.PathFor(plugins, Settings)))
            {
                Extract(stage, Settings, Program.settings);
                files.Add(Settings);
            }
            if (Program != null && (installedProgram == null || installedProgram < Program.Number))
            {
                Extract(stage, Plugin, Program.sha256);
                Extract(stage, ProgramInfo, null);
                files.Add(Plugin);
                files.Add(ProgramInfo);
            }
            return files;
        }
    }
}
