part of 'home_screen.dart';

class _LibraryHeader extends StatelessWidget {
  const _LibraryHeader({
    required this.horizontal,
    required this.desktop,
    required this.directoryMode,
    required this.canBrowseDirectory,
    required this.onSearch,
    required this.onDiscover,
    required this.onDirectory,
    required this.onUpload,
    required this.onMenu,
    required this.viewMode,
  });

  final double horizontal;
  final bool desktop;
  final bool directoryMode;
  final bool canBrowseDirectory;
  final VoidCallback onSearch;
  final VoidCallback onDiscover;
  final VoidCallback? onDirectory;
  final VoidCallback onUpload;
  final ValueChanged<String> onMenu;
  final ViewMode viewMode;

  @override
  Widget build(BuildContext context) {
    final colors = Theme.of(context).colorScheme;
    return Padding(
      padding: EdgeInsets.fromLTRB(horizontal, 14, horizontal, 0),
      child: Row(
        children: [
          _SegmentedCapsule(
            items: const ['书架', '在线'],
            selectedIndex: 0,
            onTap: (index) {
              if (index == 1) onDiscover();
            },
          ),
          const Spacer(),
          if (desktop)
            _SearchBox(onTap: onSearch)
          else
            _IconCapsule(
              children: [
                _CapsuleIcon(
                  tooltip: '搜索',
                  icon: PhosphorIconsRegular.magnifyingGlass,
                  onTap: onSearch,
                ),
                _CapsuleIcon(
                  tooltip: directoryMode ? '退出目录浏览' : '按目录浏览',
                  icon: directoryMode
                      ? PhosphorIconsFill.folderSimple
                      : PhosphorIconsRegular.folderSimple,
                  color: directoryMode ? colors.primary : null,
                  onTap: canBrowseDirectory ? onDirectory : null,
                ),
                PopupMenuButton<String>(
                  tooltip: '视图与排序',
                  onSelected: onMenu,
                  splashRadius: 20,
                  padding: EdgeInsets.zero,
                  position: PopupMenuPosition.under,
                  offset: const Offset(0, 6),
                  constraints: const BoxConstraints(
                    minWidth: 40,
                    minHeight: 40,
                  ),
                  icon: const Icon(PhosphorIconsRegular.dotsThree, size: 21),
                  itemBuilder: (_) => [
                    PopupMenuItem(
                      value: 'view',
                      child: Text(viewMode == ViewMode.grid ? '列表视图' : '封面墙'),
                    ),
                    const PopupMenuItem(value: 'title', child: Text('按标题')),
                    const PopupMenuItem(
                        value: 'addedAt', child: Text('最近添加')),
                    const PopupMenuItem(
                        value: 'lastReadAt', child: Text('最近阅读')),
                    const PopupMenuItem(value: 'rating', child: Text('评分')),
                  ],
                ),
              ],
            ),
          const SizedBox(width: 8),
          _HeaderCircle(
            icon: Icons.add_rounded,
            background: colors.primary,
            foreground: colors.onPrimary,
            tooltip: '导入',
            onTap: onUpload,
          ),
        ],
      ),
    );
  }
}

/// Fushi 顶部的浮动分段胶囊：整条一个白底胶囊，选中段填主色。
class _SegmentedCapsule extends StatelessWidget {
  const _SegmentedCapsule({
    required this.items,
    required this.selectedIndex,
    required this.onTap,
  });

  final List<String> items;
  final int selectedIndex;
  final ValueChanged<int> onTap;

  @override
  Widget build(BuildContext context) {
    final colors = Theme.of(context).colorScheme;
    return Container(
      height: 44,
      padding: const EdgeInsets.all(4),
      decoration: BoxDecoration(
        color: colors.surfaceContainerLowest,
        borderRadius: BorderRadius.circular(22),
        boxShadow: _zChromeShadow(colors),
      ),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          for (var i = 0; i < items.length; i++)
            GestureDetector(
              behavior: HitTestBehavior.opaque,
              onTap: () => onTap(i),
              child: AnimatedContainer(
                duration: const Duration(milliseconds: 180),
                curve: Curves.easeOutCubic,
                height: 36,
                padding: const EdgeInsets.symmetric(horizontal: 18),
                alignment: Alignment.center,
                decoration: BoxDecoration(
                  color: i == selectedIndex
                      ? colors.primary
                      : Colors.transparent,
                  borderRadius: BorderRadius.circular(18),
                ),
                child: Text(
                  items[i],
                  style: TextStyle(
                    fontSize: 14,
                    fontWeight: FontWeight.w600,
                    color: i == selectedIndex
                        ? colors.onPrimary
                        : colors.onSurfaceVariant,
                  ),
                ),
              ),
            ),
        ],
      ),
    );
  }
}

/// 一组图标共用一个浮动胶囊。
class _IconCapsule extends StatelessWidget {
  const _IconCapsule({required this.children});

  final List<Widget> children;

  @override
  Widget build(BuildContext context) {
    final colors = Theme.of(context).colorScheme;
    return Container(
      height: 44,
      padding: const EdgeInsets.symmetric(horizontal: 2),
      decoration: BoxDecoration(
        color: colors.surfaceContainerLowest,
        borderRadius: BorderRadius.circular(22),
        boxShadow: _zChromeShadow(colors),
      ),
      child: Row(mainAxisSize: MainAxisSize.min, children: children),
    );
  }
}

class _CapsuleIcon extends StatelessWidget {
  const _CapsuleIcon({
    required this.tooltip,
    required this.icon,
    this.color,
    this.onTap,
  });

  final String tooltip;
  final IconData icon;
  final Color? color;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final colors = Theme.of(context).colorScheme;
    return Tooltip(
      message: tooltip,
      child: InkWell(
        borderRadius: BorderRadius.circular(20),
        onTap: onTap,
        child: SizedBox(
          width: 40,
          height: 40,
          child: Icon(
            icon,
            size: 21,
            color: onTap == null
                ? colors.onSurfaceVariant.withValues(alpha: 0.4)
                : (color ?? colors.onSurface),
          ),
        ),
      ),
    );
  }
}

List<BoxShadow> _zChromeShadow(ColorScheme colors) => [
      BoxShadow(
        color: colors.primary.withValues(alpha: 0.10),
        blurRadius: 18,
        offset: const Offset(0, 6),
      ),
    ];

class _SearchBox extends StatelessWidget {
  const _SearchBox({required this.onTap});

  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final colors = Theme.of(context).colorScheme;
    final text = Theme.of(context).textTheme;
    return GestureDetector(
      onTap: onTap,
      child: Container(
        width: 360,
        height: 44,
        padding: const EdgeInsets.symmetric(horizontal: 18),
        decoration: BoxDecoration(
          color: colors.surfaceContainerLowest,
          borderRadius: BorderRadius.circular(22),
          boxShadow: _zChromeShadow(colors),
        ),
        child: Row(
          children: [
            Icon(
              PhosphorIconsRegular.magnifyingGlass,
              size: 21,
              color: colors.onSurfaceVariant,
            ),
            const SizedBox(width: 10),
            Text(
              '搜索书名、作者',
              style: text.bodyMedium?.copyWith(color: colors.onSurfaceVariant),
            ),
          ],
        ),
      ),
    );
  }
}

class _HeaderCircle extends StatelessWidget {
  const _HeaderCircle({
    required this.icon,
    required this.background,
    required this.foreground,
    required this.tooltip,
    required this.onTap,
  });

  final IconData icon;
  final Color background;
  final Color foreground;
  final String tooltip;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    return Tooltip(
      message: tooltip,
      child: Material(
        color: background,
        shape: const CircleBorder(),
        child: InkWell(
          customBorder: const CircleBorder(),
          onTap: onTap,
          child: SizedBox(
            width: 48,
            height: 48,
            child: Icon(icon, size: 22, color: foreground),
          ),
        ),
      ),
    );
  }
}

class _FilterPill extends StatelessWidget {
  const _FilterPill({
    required this.label,
    required this.selected,
    required this.onTap,
  });

  final String label;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final colors = Theme.of(context).colorScheme;
    final text = Theme.of(context).textTheme;
    return Padding(
      padding: const EdgeInsets.only(right: 8),
      child: Material(
        color: selected ? colors.primaryContainer : colors.surfaceContainerLowest,
        borderRadius: BorderRadius.circular(20),
        child: InkWell(
          borderRadius: BorderRadius.circular(20),
          onTap: onTap,
          child: Container(
            height: 40,
            padding: const EdgeInsets.symmetric(horizontal: 18),
            alignment: Alignment.center,
            child: Text(
              label,
              style: text.labelLarge?.copyWith(
                color: selected ? colors.onPrimaryContainer : colors.onSurface,
                fontWeight: FontWeight.w600,
              ),
            ),
          ),
        ),
      ),
    );
  }
}

class _FushiContinueBanner extends ConsumerStatefulWidget {
  const _FushiContinueBanner();

  @override
  ConsumerState<_FushiContinueBanner> createState() =>
      _FushiContinueBannerState();
}

class _FushiContinueBannerState extends ConsumerState<_FushiContinueBanner> {
  Work? _work;

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    try {
      final response = await ref.read(workApiProvider).listWorks(
            const WorkQuery(
              pageSize: 12,
              sortBy: 'lastReadAt',
              sortOrder: 'desc',
            ),
          );
      if (!mounted) return;
      Work? next;
      for (final work in response.works) {
        if (work.hasReadingProgress) {
          next = work;
          break;
        }
      }
      setState(() => _work = next);
    } catch (_) {
      if (mounted) setState(() => _work = null);
    }
  }

  @override
  Widget build(BuildContext context) {
    final work = _work;
    if (work == null) return const SizedBox.shrink();
    final colors = Theme.of(context).colorScheme;
    final text = Theme.of(context).textTheme;
    final serverUrl = ref.watch(authProvider).serverUrl;
    final desktop = MediaQuery.sizeOf(context).width >= 900;
    final target = work.continueTarget;
    final label = target == null
        ? '${work.progress}%'
        : '${target.unit.displayLabel} · 已读 ${work.progress}%';

    return Material(
      color: colors.secondaryContainer,
      borderRadius: BorderRadius.circular(desktop ? 20 : 16),
      clipBehavior: Clip.antiAlias,
      child: InkWell(
        onTap: () async {
          await context.push(work.readerRoute());
          if (mounted) await _load();
        },
        child: Padding(
          padding: EdgeInsets.all(desktop ? 20 : 16),
          child: Row(
            children: [
              SizedBox(
                width: desktop ? 96 : 88,
                height: desktop ? 128 : 120,
                child: ClipRRect(
                  borderRadius: BorderRadius.circular(12),
                  child: AuthenticatedImage(
                    imageUrl: work.resolvedCoverUrl(serverUrl),
                    fit: BoxFit.cover,
                    placeholder:
                        ColoredBox(color: colors.surfaceContainerHighest),
                    errorWidget:
                        ColoredBox(color: colors.surfaceContainerHighest),
                  ),
                ),
              ),
              SizedBox(width: desktop ? 20 : 16),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      '继续阅读',
                      style: text.labelMedium?.copyWith(
                        color: colors.primary,
                        fontWeight: FontWeight.w700,
                      ),
                    ),
                    const SizedBox(height: 4),
                    Text(
                      work.title,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: text.titleLarge?.copyWith(
                        fontSize: desktop ? 22 : 20,
                        fontWeight: FontWeight.w600,
                      ),
                    ),
                    SizedBox(height: desktop ? 12 : 10),
                    ClipRRect(
                      borderRadius: BorderRadius.circular(2),
                      child: LinearProgressIndicator(
                        value: work.progress / 100,
                        minHeight: 4,
                        color: colors.primary,
                        backgroundColor:
                            colors.onSurface.withValues(alpha: 0.12),
                      ),
                    ),
                    const SizedBox(height: 8),
                    Text(
                      label,
                      style: text.labelMedium?.copyWith(
                        color: colors.onSurfaceVariant,
                      ),
                    ),
                  ],
                ),
              ),
              if (desktop) ...[
                const SizedBox(width: 24),
                FilledButton.icon(
                  onPressed: () async {
                    await context.push(work.readerRoute());
                    if (mounted) await _load();
                  },
                  style: FilledButton.styleFrom(
                    backgroundColor: colors.primary,
                    foregroundColor: colors.onPrimary,
                    minimumSize: const Size(104, 48),
                    shape: RoundedRectangleBorder(
                      borderRadius: BorderRadius.circular(24),
                    ),
                  ),
                  icon: const Icon(Icons.play_arrow_rounded, size: 20),
                  label: const Text('继续'),
                ),
              ],
            ],
          ),
        ),
      ),
    );
  }
}
