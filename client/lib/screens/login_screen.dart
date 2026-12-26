import 'package:flutter/material.dart';

import '../services/session_service.dart';
import '../theme/app_theme.dart';
import '../widgets/mobile_theme_canvas.dart';

/// Account entry uses the same phone canvas and stadium artwork as the lobby.
/// Desktop browsers keep this mobile composition, as specified in DESIGN.md.
class LoginScreen extends StatefulWidget {
  final SessionService sessions;
  final String baseUrl;
  final String deviceId;

  const LoginScreen({
    super.key,
    required this.sessions,
    required this.baseUrl,
    required this.deviceId,
  });

  @override
  State<LoginScreen> createState() => _LoginScreenState();
}

class _LoginScreenState extends State<LoginScreen> {
  final _identifierController = TextEditingController();
  final _passwordController = TextEditingController();
  bool _agreed = false;
  bool _obscure = true;
  bool _submitting = false;
  bool _registering = false;
  String? _error;

  @override
  void dispose() {
    _identifierController.dispose();
    _passwordController.dispose();
    super.dispose();
  }

  // 后端校验 identifier（邮箱或 3-32 位用户名）与密码（>=7），客户端只拦
  // 空值，不拦纯用户名。
  bool get _formValid =>
      _identifierController.text.trim().isNotEmpty &&
      _passwordController.text.length >= 7 &&
      _agreed;

  void _goBack() {
    final nav = Navigator.of(context);
    if (nav.canPop()) nav.pop();
  }

  Future<void> _submit() async {
    if (!_formValid || _submitting) return;
    setState(() {
      _submitting = true;
      _error = null;
    });
    try {
      final submit =
          _registering ? widget.sessions.register : widget.sessions.login;
      final credentials = await submit(
        baseUrl: widget.baseUrl,
        deviceId: widget.deviceId,
        identifier: _identifierController.text,
        password: _passwordController.text,
      );
      if (!mounted) return;
      Navigator.pop(context, credentials);
    } catch (error) {
      if (!mounted) return;
      setState(() {
        _submitting = false;
        _error = error is SessionException && error.statusCode == 409
            ? '账号已注册，请登录'
            : error is SessionException && error.statusCode == 401
                ? '账号或密码不正确'
                : '暂时无法完成，请稍后再试';
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      backgroundColor: AppColors.night,
      body: MobileThemeCanvas(
        backgroundAsset: 'assets/images/stadium-sunset.png',
        overlayColor: const Color(0x26070B12),
        child: DecoratedBox(
          decoration: const BoxDecoration(
            gradient: LinearGradient(
              begin: Alignment.topCenter,
              end: Alignment.bottomCenter,
              stops: [0, 0.25, 0.52, 1],
              colors: [
                Color(0x33070B12),
                Color(0x55070B12),
                Color(0xE6070B12),
                Color(0xF2070B12),
              ],
            ),
          ),
          child: Material(
            type: MaterialType.transparency,
            child: SafeArea(
              child: LayoutBuilder(
                builder: (context, constraints) => SingleChildScrollView(
                  keyboardDismissBehavior:
                      ScrollViewKeyboardDismissBehavior.onDrag,
                  padding: const EdgeInsets.fromLTRB(24, 12, 24, 24),
                  child: AutofillGroup(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      children: [
                        Row(
                          children: [
                            IconButton(
                              tooltip: '返回比赛',
                              onPressed: _goBack,
                              style: IconButton.styleFrom(
                                backgroundColor: const Color(0x66070B12),
                                minimumSize: const Size(48, 48),
                              ),
                              icon: const Icon(Icons.arrow_back_rounded),
                            ),
                            const SizedBox(width: AppSpacing.sm),
                            const Text(
                              '球球 QIUQIU',
                              style: TextStyle(
                                fontSize: 16,
                                fontWeight: FontWeight.w800,
                                letterSpacing: 1.5,
                              ),
                            ),
                          ],
                        ),
                        SizedBox(
                          height: (constraints.maxHeight * 0.075).clamp(20, 64),
                        ),
                        const Text(
                          '嗨，来了。\n先看球。',
                          style: TextStyle(
                            fontSize: 40,
                            height: 1.18,
                            fontWeight: FontWeight.w900,
                            color: AppColors.ink,
                            shadows: [
                              Shadow(color: Color(0xAA070B12), blurRadius: 16),
                            ],
                          ),
                        ),
                        const SizedBox(height: AppSpacing.xs),
                        const Text(
                          '每场比赛，都有球球陪你。',
                          style: TextStyle(
                            fontSize: 14,
                            color: AppColors.ink,
                            shadows: [
                              Shadow(color: Color(0xCC070B12), blurRadius: 8),
                            ],
                          ),
                        ),
                        const SizedBox(height: AppSpacing.xl),
                        _formColumn,
                      ],
                    ),
                  ),
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }

  Widget get _formColumn {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(
          _registering ? '注册球球' : '登录球球',
          style: const TextStyle(
            fontSize: 24,
            fontWeight: FontWeight.w800,
            color: AppColors.ink,
          ),
        ),
        const SizedBox(height: AppSpacing.xs),
        const Text(
          '让你的看球记忆，跟着账号一起回来。',
          style: TextStyle(fontSize: 14, height: 1.5, color: AppColors.muted),
        ),
        const SizedBox(height: AppSpacing.lg),
        TextField(
          controller: _identifierController,
          keyboardType: TextInputType.text,
          textInputAction: TextInputAction.next,
          autofillHints: const [AutofillHints.username, AutofillHints.email],
          style: const TextStyle(color: AppColors.ink),
          decoration: _inputDecoration('账号', hint: '邮箱或用户名'),
          onChanged: (_) => setState(() {}),
        ),
        const SizedBox(height: AppSpacing.md),
        TextField(
          controller: _passwordController,
          obscureText: _obscure,
          textInputAction: TextInputAction.done,
          autofillHints: [
            _registering ? AutofillHints.newPassword : AutofillHints.password,
          ],
          style: const TextStyle(color: AppColors.ink),
          decoration: _inputDecoration('密码（至少 7 位）').copyWith(
            suffixIcon: IconButton(
              tooltip: _obscure ? '显示密码' : '隐藏密码',
              icon: Icon(
                _obscure
                    ? Icons.visibility_outlined
                    : Icons.visibility_off_outlined,
                size: 20,
                color: AppColors.muted,
              ),
              onPressed: () => setState(() => _obscure = !_obscure),
            ),
          ),
          onChanged: (_) => setState(() {}),
          onSubmitted: (_) => _submit(),
        ),
        const SizedBox(height: AppSpacing.xs),
        CheckboxListTile(
          value: _agreed,
          onChanged: (value) => setState(() => _agreed = value ?? false),
          controlAffinity: ListTileControlAffinity.leading,
          contentPadding: EdgeInsets.zero,
          dense: true,
          activeColor: AppColors.championBlue,
          title: const Text(
            '我已阅读并同意用户协议与隐私政策',
            style: TextStyle(fontSize: 13, color: AppColors.muted),
          ),
        ),
        if (_error != null) ...[
          Semantics(
            liveRegion: true,
            child: Text(
              _error!,
              style: const TextStyle(fontSize: 14, color: AppColors.red),
            ),
          ),
          const SizedBox(height: AppSpacing.sm),
        ],
        const SizedBox(height: AppSpacing.xs),
        FilledButton(
          onPressed: _formValid && !_submitting ? _submit : null,
          style: FilledButton.styleFrom(
            backgroundColor: AppColors.championBlue,
            foregroundColor: Colors.white,
            disabledBackgroundColor: const Color(0xFF526174),
            disabledForegroundColor: AppColors.muted,
            minimumSize: const Size.fromHeight(52),
            shape: RoundedRectangleBorder(
              borderRadius: BorderRadius.circular(8),
            ),
          ),
          child: _submitting
              ? const SizedBox(
                  width: 18,
                  height: 18,
                  child: CircularProgressIndicator(strokeWidth: 2),
                )
              : Text(_registering ? '注册' : '登录'),
        ),
        const SizedBox(height: AppSpacing.xs),
        TextButton(
          onPressed: _submitting
              ? null
              : () => setState(() {
                    _registering = !_registering;
                    _error = null;
                  }),
          child: Text(_registering ? '已有账号，去登录' : '没有账号，去注册'),
        ),
        const SizedBox(height: AppSpacing.xxs),
        Text(
          _registering ? '注册会保存当前看球关系；删除过的关系不会恢复。' : '已有账号输入原密码；首次使用请主动注册。',
          style: const TextStyle(
            fontSize: 13,
            height: 1.5,
            color: AppColors.muted,
          ),
        ),
      ],
    );
  }

  InputDecoration _inputDecoration(String label, {String? hint}) {
    const radius = BorderRadius.all(Radius.circular(8));
    const side = BorderSide(color: AppColors.line);
    return InputDecoration(
      labelText: label,
      hintText: hint,
      hintStyle: const TextStyle(fontSize: 14, color: AppColors.muted),
      labelStyle: const TextStyle(fontSize: 14, color: AppColors.muted),
      filled: true,
      fillColor: const Color(0xF2111824),
      contentPadding: const EdgeInsets.symmetric(horizontal: 16, vertical: 16),
      border: const OutlineInputBorder(borderRadius: radius, borderSide: side),
      enabledBorder: const OutlineInputBorder(
        borderRadius: radius,
        borderSide: side,
      ),
      focusedBorder: const OutlineInputBorder(
        borderRadius: radius,
        borderSide: BorderSide(color: AppColors.skyBlue, width: 2),
      ),
    );
  }
}
