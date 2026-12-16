using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Linq;
using System.Text.RegularExpressions;
using System.Web.Script.Serialization;

namespace ViceSubNative
{
    sealed class Installation
    {
        const string BackupFolder = "ViceSubNative-backups";
        const string BackupPattern = @"\A[0-9]{8}T[0-9]{12}Z\z";
        public readonly string Runner;
        readonly string plugins;

        static string SafePath(string root, string name)
        {
            var path = Path.Combine(root, name);
            try
            {
                if ((File.GetAttributes(path) & FileAttributes.ReparsePoint) != 0)
                    throw new IOException("无法使用链接或目录联接 " + path);
            }
            catch (FileNotFoundException) { }
            catch (DirectoryNotFoundException) { }
            return path;
        }

        public static string PathFor(string root, string name)
        {
            if (!Package.Managed.Contains(name)) throw new InvalidDataException("非模组文件 " + name);
            var path = name.Split('/').Aggregate(root, SafePath);
            if (Directory.Exists(path)) throw new IOException("文件位置被文件夹占用 " + path);
            return path;
        }

        public Installation(string selection)
        {
            selection = selection.Trim().Trim('"');
            if (selection.Length == 0) throw new ArgumentException("请选择启动器目录。");
            var path = Path.GetFullPath(selection);
            var fileName = Path.GetFileName(path);
            if (String.Equals(fileName, "vodka.exe", StringComparison.OrdinalIgnoreCase) ||
                String.Equals(fileName, "larp.exe", StringComparison.OrdinalIgnoreCase))
                path = Path.GetDirectoryName(path);
            Runner = new DirectoryInfo(path).FullName;
            plugins = SafePath(Runner, "plugins");
            if (!Directory.Exists(plugins) || !File.Exists(Path.Combine(Runner, "vise_core.dll")))
                throw new DirectoryNotFoundException("请选择已安装 VISE 的启动器目录，里面应有 vise_core.dll 和 plugins。");
            SafePath(plugins, "ViceSubNative");
        }

        public string Status(Package package, out bool compatible)
        {
            var program = Package.Installed(plugins, true);
            var catalog = Package.Installed(plugins, false);
            var missing = package.MissingComponent(program, catalog);
            compatible = missing == null;
            var current = "当前    程序 " + (program == null ? "未识别" : program.ToString()) +
                "    ·    字幕 " + (catalog == null ? "未识别" : catalog.ToString());
            if (!compatible) return current + "\n" + missing;
            var updateProgram = package.Program != null && (program == null || program < package.Program.Number);
            var updateCatalog = package.Subtitles != null && (catalog == null || catalog < package.Subtitles.Number);
            if (updateProgram && updateCatalog) return current + "\n将安装程序和字幕。";
            if (updateProgram) return current + "\n只更新程序，保留当前字幕。";
            if (updateCatalog) return current + "\n只更新字幕，保留当前程序。";
            return current + "\n已安装相同或更新版本，无需升级。";
        }

        public string[] Backups()
        {
            var root = SafePath(Runner, BackupFolder);
            if (!Directory.Exists(root)) return new string[0];
            return Directory.GetDirectories(root).Select(Path.GetFileName)
                .Where(name => Regex.IsMatch(name, BackupPattern) &&
                    File.Exists(SafePath(SafePath(root, name), "manifest.json")))
                .OrderByDescending(name => name).ToArray();
        }

        static void CheckClosed()
        {
            foreach (var name in new[] { "vodka", "vodka-launcher", "larp", "game_scarlett_master" })
                if (Process.GetProcessesByName(name).Length != 0)
                    throw new IOException("请先退出游戏和启动器，再更改模组。");
        }

        static string Fingerprint(string path)
        {
            return File.Exists(path) ? Package.Hash(path) : null;
        }

        List<string> PrepareRestore(string stage, string identifier)
        {
            if (!Regex.IsMatch(identifier, BackupPattern)) throw new ArgumentException("回滚编号无效。");
            var root = SafePath(SafePath(Runner, BackupFolder), identifier);
            var manifest = SafePath(root, "manifest.json");
            if (new FileInfo(manifest).Length > 4096) throw new InvalidDataException("备份记录无效。");
            var before = new JavaScriptSerializer().Deserialize<Dictionary<string, string>>(File.ReadAllText(manifest));
            if (before == null || before.Count == 0) throw new InvalidDataException("备份记录为空。");
            var files = new List<string>();
            foreach (var item in before)
            {
                var source = PathFor(root, item.Key);
                if (Fingerprint(source) != item.Value) throw new InvalidDataException("备份校验失败 " + item.Key);
                if (item.Key == Package.Settings && File.Exists(PathFor(plugins, item.Key))) continue;
                if (item.Value != null)
                {
                    var copy = Path.Combine(stage, item.Key);
                    File.Copy(source, copy);
                    if (Package.Hash(copy) != item.Value) throw new IOException("无法暂存备份 " + item.Key);
                }
                files.Add(item.Key);
            }
            return files;
        }

        static void Replace(string source, string destination)
        {
            if (!File.Exists(source)) File.Delete(destination);
            else if (File.Exists(destination)) File.Replace(source, destination, null);
            else File.Move(source, destination);
        }

        string Apply(string stage, List<string> files)
        {
            var before = new Dictionary<string, string>();
            var after = new Dictionary<string, string>();
            foreach (var name in files)
            {
                var previous = Fingerprint(PathFor(plugins, name));
                var next = Fingerprint(PathFor(stage, name));
                if (previous == next) continue;
                before.Add(name, previous);
                after.Add(name, next);
            }
            if (before.Count == 0) return null;
            var id = DateTime.UtcNow.ToString("yyyyMMdd'T'HHmmssffffff'Z'", CultureInfo.InvariantCulture);
            var backup = SafePath(SafePath(Runner, BackupFolder), id);
            if (Directory.Exists(backup)) throw new IOException("备份目录已存在，请重试。");
            Directory.CreateDirectory(Path.Combine(backup, "ViceSubNative"));
            foreach (var item in before)
            {
                if (item.Value == null) continue;
                var copy = PathFor(backup, item.Key);
                File.Copy(PathFor(plugins, item.Key), copy);
                if (Package.Hash(copy) != item.Value) throw new IOException("备份校验失败 " + item.Key);
            }
            File.WriteAllText(Path.Combine(backup, "manifest.json"), new JavaScriptSerializer().Serialize(before));
            var changed = new Stack<string>();
            try
            {
                CheckClosed();
                Directory.CreateDirectory(SafePath(plugins, "ViceSubNative"));
                foreach (var item in after)
                {
                    var path = PathFor(plugins, item.Key);
                    if (Fingerprint(path) != before[item.Key]) throw new IOException("文件正在被其他程序修改 " + path);
                    Replace(PathFor(stage, item.Key), path);
                    changed.Push(item.Key);
                    if (Fingerprint(path) != item.Value) throw new IOException("安装校验失败 " + item.Key);
                }
            }
            catch (Exception cause)
            {
                var failures = new List<string>();
                foreach (var name in changed)
                {
                    try
                    {
                        var path = PathFor(plugins, name);
                        if (before[name] != null)
                        {
                            var copy = PathFor(stage, name);
                            File.Copy(PathFor(backup, name), copy, true);
                            Replace(copy, path);
                        }
                        else if (File.Exists(path))
                        {
                            File.Delete(path);
                        }
                        if (Fingerprint(path) != before[name]) failures.Add(name);
                    }
                    catch (Exception) { failures.Add(name); }
                }
                if (failures.Count != 0)
                    throw new IOException("请用回滚编号 " + id + " 恢复 " + String.Join(", ", failures), cause);
                throw;
            }
            return id;
        }

        public string Run(Package package, string action, string identifier = null)
        {
            CheckClosed();
            var mutex = SafePath(Runner, ".ViceSubNative.lock");
            using (new FileStream(mutex, FileMode.OpenOrCreate, FileAccess.Write, FileShare.None, 4096, FileOptions.DeleteOnClose))
            {
                var stage = Path.Combine(Runner, ".ViceSubNative-" + Guid.NewGuid().ToString("N"));
                Directory.CreateDirectory(Path.Combine(stage, "ViceSubNative"));
                try
                {
                    List<string> files;
                    if (action == "--install") files = package.Prepare(plugins, stage);
                    else if (action == "--uninstall") files = Package.Managed.Where(name => name != Package.Settings).ToList();
                    else if (action == "--restore") files = PrepareRestore(stage, identifier);
                    else throw new ArgumentException("未知操作 " + action);
                    var backup = Apply(stage, files);
                    return backup == null ? "无需更改。已保留相同或更新的文件。" : "操作成功。Rollback ID " + backup;
                }
                finally { Directory.Delete(stage, true); }
            }
        }
    }
}
