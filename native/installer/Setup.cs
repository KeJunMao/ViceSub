using System;
using System.Drawing;
using System.IO;
using System.Text;
using System.Threading.Tasks;
using System.Windows.Forms;

namespace ViceSubNative
{
    sealed class Setup : Form
    {
        readonly Package package;
        readonly TextBox folder = new TextBox();
        readonly ComboBox history = new ComboBox();
        readonly Label status = new Label();
        readonly Button install = new Button();
        readonly Button restore = new Button();
        readonly Button remove = new Button();
        readonly Timer debounce = new Timer { Interval = 300 };
        sealed class TargetState
        {
            public string Status;
            public string[] Backups;
            public bool Compatible;
        }

        readonly string last = Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData),
                                            "ViceSubNative", "runner.txt");
        bool busy;
        int refreshVersion;

        void Place(Control control, string text, int left, int top, int width, int height)
        {
            control.Text = text;
            control.SetBounds(left, top, width, height);
            Controls.Add(control);
        }

        public Setup(Package source)
        {
            package = source;
            Text = "ViceSub Native  ·  " + source.Title;
            Font = new Font("Microsoft YaHei UI", 9F);
            BackColor = Color.White;
            AutoScaleMode = AutoScaleMode.Dpi;
            AutoScaleDimensions = new SizeF(96, 96);
            ClientSize = new Size(560, 366);
            StartPosition = FormStartPosition.CenterScreen;
            FormBorderStyle = FormBorderStyle.FixedDialog;
            MaximizeBox = false;
            AllowDrop = true;
            Place(new Label { Font = new Font(Font.FontFamily, 15F, FontStyle.Bold) },
                  source.Title, 22, 18, 310, 36);
            Place(new Label { TextAlign = ContentAlignment.MiddleRight, ForeColor = Color.DimGray },
                  "GTA VI 1.0.2.1   /   VISE 0.5.2", 308, 20, 226, 28);
            Place(new Label(), source.Description, 24, 60, 510, 24);
            Place(new Label(), "启动器目录　可拖入文件夹或 vodka.exe", 24, 99, 500, 24);
            Place(folder, "", 26, 126, 413, 28);
            var browse = new Button();
            Place(browse, "浏览…", 448, 123, 86, 30);
            Place(status, "", 24, 164, 512, 46);
            Place(new Label { ForeColor = Color.DimGray }, "撤销一次操作（最近的在前）", 24, 220, 400, 23);
            history.DropDownStyle = ComboBoxStyle.DropDownList;
            Place(history, "", 26, 245, 310, 28);
            Place(restore, "回滚", 346, 242, 86, 30);
            Place(remove, "卸载", 448, 242, 86, 30);
            var notice = new LinkLabel { LinkColor = Color.SteelBlue };
            Place(notice, "来源与许可", 24, 314, 116, 30);
            Place(install, source.Action, 384, 303, 150, 40);
            install.BackColor = Color.FromArgb(0, 99, 167);
            install.ForeColor = Color.White;
            install.FlatStyle = FlatStyle.Flat;
            AcceptButton = install;
            browse.Click += delegate {
                using (var picker = new FolderBrowserDialog { Description = "选择已安装 VISE 的启动器目录", ShowNewFolderButton = false })
                {
                    if (Directory.Exists(folder.Text)) picker.SelectedPath = folder.Text;
                    if (picker.ShowDialog(this) == DialogResult.OK) folder.Text = picker.SelectedPath;
                }
            };
            DragEnter += delegate(object sender, DragEventArgs args) {
                if (args.Data.GetDataPresent(DataFormats.FileDrop)) args.Effect = DragDropEffects.Copy;
            };
            DragDrop += delegate(object sender, DragEventArgs args) {
                var dropped = args.Data.GetData(DataFormats.FileDrop) as string[];
                if (dropped != null && dropped.Length > 0) folder.Text = dropped[0];
            };
            folder.TextChanged += delegate {
                debounce.Stop();
                InvalidateTarget();
                debounce.Start();
            };
            debounce.Tick += delegate { debounce.Stop(); RefreshTarget(); };
            install.Click += delegate { Execute("--install"); };
            restore.Click += delegate { Execute("--restore"); };
            remove.Click += delegate { Execute("--uninstall"); };
            notice.LinkClicked += delegate { ShowNotice(); };
            FormClosing += delegate(object sender, FormClosingEventArgs args) { args.Cancel = busy; };
            Shown += delegate {
                var local = AppDomain.CurrentDomain.BaseDirectory;
                if (File.Exists(Path.Combine(local, "vise_core.dll"))) folder.Text = local;
                else if (File.Exists(last))
                {
                    try { folder.Text = File.ReadAllText(last); }
                    catch (IOException) { }
                    catch (UnauthorizedAccessException) { }
                }
                debounce.Stop();
                RefreshTarget();
            };
        }

        void InvalidateTarget()
        {
            ++refreshVersion;
            history.Items.Clear();
            history.Enabled = install.Enabled = restore.Enabled = remove.Enabled = false;
            status.Text = "正在检查目录…";
        }

        async void RefreshTarget()
        {
            InvalidateTarget();
            var version = refreshVersion;
            var selection = folder.Text;
            try
            {
                var state = await Task.Run(() => {
                    var target = new Installation(selection);
                    bool compatible;
                    return new TargetState {
                        Status = target.Status(package, out compatible),
                        Backups = target.Backups(),
                        Compatible = compatible
                    };
                });
                if (IsDisposed || version != refreshVersion || busy) return;
                status.Text = state.Status;
                history.Items.AddRange(state.Backups);
                if (history.Items.Count > 0) history.SelectedIndex = 0;
                restore.Enabled = history.Enabled = history.Items.Count > 0;
                install.Enabled = state.Compatible;
                remove.Enabled = true;
            }
            catch (Exception error)
            {
                if (!IsDisposed && version == refreshVersion && !busy) status.Text = error.Message;
            }
        }

        async void Execute(string action)
        {
            if (busy) return;
            var destination = folder.Text;
            var identifier = history.Text;
            if (action != "--install")
            {
                var question = action == "--restore" ? "撤销 " + identifier + " 涉及的文件改动？" : "移除程序和字幕，保留个人设置与备份？";
                if (MessageBox.Show(this, question, Text, MessageBoxButtons.YesNo, MessageBoxIcon.Question,
                                    MessageBoxDefaultButton.Button2) != DialogResult.Yes) return;
            }
            ++refreshVersion;
            busy = true;
            Enabled = false;
            UseWaitCursor = true;
            status.Text = "正在校验文件并备份变更，请稍候…";
            try
            {
                var target = new Installation(destination);
                var result = await Task.Run(() => target.Run(package, action, identifier));
                try
                {
                    Directory.CreateDirectory(Path.GetDirectoryName(last));
                    File.WriteAllText(last, target.Runner);
                }
                catch (IOException) { }
                catch (UnauthorizedAccessException) { }
                if (action == "--install") result += "\n进入游戏后按 Ctrl + Alt + E 编辑字幕。";
                MessageBox.Show(this, result, Text, MessageBoxButtons.OK, MessageBoxIcon.Information);
            }
            catch (Exception error) { MessageBox.Show(this, error.Message, Text, MessageBoxButtons.OK, MessageBoxIcon.Error); }
            finally
            {
                busy = false;
                Enabled = true;
                UseWaitCursor = false;
                RefreshTarget();
            }
        }

        void ShowNotice()
        {
            using (var dialog = new Form { Text = "来源与许可", Size = new Size(660, 510), StartPosition = FormStartPosition.CenterParent })
            {
                var text = package.Read("NOTICE.md") + "\n\n" + package.Read("third_party/vise/LICENSE") + "\n\n" + package.Read("LICENSE");
                dialog.Controls.Add(new TextBox { Multiline = true, ReadOnly = true, ScrollBars = ScrollBars.Vertical,
                    Dock = DockStyle.Fill, Text = text.Replace("\r\n", "\n").Replace("\n", "\r\n") });
                dialog.ShowDialog(this);
            }
        }

        [STAThread]
        static int Main(string[] args)
        {
            try
            {
                if (args.Length != 0)
                {
                    var encoding = new UTF8Encoding(false);
                    Console.SetOut(new StreamWriter(Console.OpenStandardOutput(), encoding) { AutoFlush = true });
                    Console.SetError(new StreamWriter(Console.OpenStandardError(), encoding) { AutoFlush = true });
                }
                using (var package = new Package())
                {
                    if (args.Length == 0)
                    {
                        Application.EnableVisualStyles();
                        Application.SetCompatibleTextRenderingDefault(false);
                        Application.Run(new Setup(package));
                    }
                    else
                    {
                        if (args.Length != (args[0] == "--restore" ? 3 : 2))
                            throw new ArgumentException("请依次提供操作、启动器目录和回滚编号（仅 --restore 需要）。");
                        var target = new Installation(args[1]);
                        bool compatible;
                        Console.WriteLine(args[0] == "--status" ? target.Status(package, out compatible) :
                            target.Run(package, args[0], args.Length == 3 ? args[2] : null));
                    }
                }
                return 0;
            }
            catch (Exception error)
            {
                if (args.Length == 0) MessageBox.Show(error.Message, "ViceSub Native", MessageBoxButtons.OK, MessageBoxIcon.Error);
                else Console.Error.WriteLine(error.Message);
                return 1;
            }
        }
    }
}
