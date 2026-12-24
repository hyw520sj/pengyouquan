package handler

import (
	"encoding/json"
	"strconv"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/kingwrcy/moments/db"
	"github.com/kingwrcy/moments/vo"
	"github.com/labstack/echo/v4"
	"github.com/samber/do/v2"
	"golang.org/x/crypto/bcrypt"
)

type UserHandler struct {
	base BaseHandler
}

type loginSuccessDTO struct {
	Token    string `json:"token,omitempty"`    // token
	Username string `json:"username,omitempty"` //用户名
	Id       int32  `json:"id,omitempty"`       //用户ID
	Role     string `json:"role,omitempty"`     //角色: admin/user/readonly
}

func NewUserHandler(injector do.Injector) *UserHandler {
	return &UserHandler{do.MustInvoke[BaseHandler](injector)}
}

// Login godoc
//
//	@Tags		User
//	@Summary	用户登录
//	@Accept		json
//	@Produce	json
//	@Param		object	body		vo.LoginReq	true	"用户登录"
//	@Success	200		{object}	loginSuccessDTO
//	@Router		/api/user/login [post]
func (u UserHandler) Login(c echo.Context) error {
	var req vo.LoginReq
	err := c.Bind(&req)
	if err != nil {
		return FailResp(c, ParamError)
	}

	var user db.User
	err = u.base.db.Where("username = ?", req.Username).First(&user).Error
	if err != nil {
		return FailRespWithMsg(c, Fail, "用户不存在或密码不正确")
	}
	if bcrypt.CompareHashAndPassword([]byte(user.Password), []byte(req.Password)) != nil {
		return FailRespWithMsg(c, Fail, "用户不存在或密码不正确")
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"username": user.Username,
		"userId":   user.Id,
	})

	tokenString, err := token.SignedString([]byte(u.base.cfg.JwtKey))
	if err != nil {
		u.base.log.Error().Msgf("生成jwt token异常:%s", err)
		return FailRespWithMsg(c, Fail, "登录异常")
	}
	return SuccessResp(c, loginSuccessDTO{
		Token:    tokenString,
		Username: user.Username,
		Id:       user.Id,
		Role:     user.Role,
	})
}

// Reg godoc
//
//	@Tags		User
//	@Summary	用户注册
//	@Accept		json
//	@Produce	json
//	@Param		object	body	vo.RegReq	true	"用户注册"
//	@Success	200
//	@Router		/api/user/reg [post]
func (u UserHandler) Reg(c echo.Context) error {
	var (
		req         vo.RegReq
		count       int64
		user        db.User
		now         = time.Now()
		sysConfig   db.SysConfig
		sysConfigVO vo.FullSysConfigVO
	)

	u.base.db.First(&sysConfig)
	_ = json.Unmarshal([]byte(sysConfig.Content), &sysConfigVO)

	if !sysConfigVO.EnableRegister {
		return FailRespWithMsg(c, Fail, "当前未开启注册用户")
	}

	err := c.Bind(&req)
	if err != nil {
		return FailResp(c, ParamError)
	}

	if len(req.Username) < 3 {
		return FailRespWithMsg(c, Fail, "用户名最少3个字符")
	}
	if req.Password != req.RepeatPassword {
		return FailRespWithMsg(c, Fail, "两次密码不一致")
	}
	u.base.db.Table("User").Where("username = ?", req.Username).Count(&count)
	if count > 0 {
		return FailRespWithMsg(c, Fail, "用户名已存在")
	}
	user.Username = req.Username
	pwd, err := bcrypt.GenerateFromPassword([]byte(req.Password), 10)
	if err != nil {
		u.base.log.Error().Msgf("密码加密异常:%s", err)
		return FailRespWithMsg(c, Fail, "密码加密异常")
	}
	user.Password = string(pwd)
	user.CreatedAt = &now
	user.UpdatedAt = &now
	user.Nickname = req.Username
	user.AvatarUrl = "/avatar.webp"
	user.Slogan = "修道者，逆天而行，注定要一生孤独。"
	user.CoverUrl = "/cover.webp"
	if err := u.base.db.Save(&user).Error; err != nil {
		u.base.log.Error().Msgf("注册用户异常:%s", err)
		return FailRespWithMsg(c, Fail, "注册用户异常")
	}
	return SuccessResp(c, h{})
}

// ProfileForUser godoc
//
//	@Tags		User
//	@Summary	获取指定用户信息
//	@Accept		json
//	@Produce	json
//	@param		string	path		string	true	"用户名"
//	@Success	200		{object}	db.User
//	@Router		/api/user/profile/{username} [post]
func (u UserHandler) ProfileForUser(c echo.Context) error {
	username := c.Param("username")
	var user db.User
	// 该路径对未登录用户也开放（头像/昵称展示），不返回 email
	u.base.db.Select("username", "nickname", "slogan", "id", "avatarUrl", "coverUrl").Find(&user, "username = ?", username)
	return SuccessResp(c, user)
}

// Profile godoc
//
//	@Tags			User
//	@Summary		获取用户信息
//	@Description	当前如果已经登录了,获取当前用户信息,否则获取管理员的用户信息
//	@Accept			json
//	@Produce		json
//	@Success		200	{object}	db.User
//	@Router			/user/profile [post]
func (u UserHandler) Profile(c echo.Context) error {

	context := c.(CustomContext)
	currentUser := context.CurrentUser()
	if currentUser == nil {
		// 未登录分支：该接口在登录页也会被调用，属于公开资料，不返回 email
		u.base.db.Select("username", "nickname", "slogan", "id", "avatarUrl", "coverUrl").First(&currentUser)
	}

	return SuccessResp(c, currentUser)
}

// SaveProfile godoc
//
//	@Tags		User
//	@Summary	保存用户信息
//	@Accept		json
//	@Produce	json
//	@Param		object		body	vo.ProfileReq	true	"保存用户信息"
//	@Param		x-api-token	header	string			true	"登录TOKEN"
//	@Success	200
//	@Router		/api/user/saveProfile [post]
func (u UserHandler) SaveProfile(c echo.Context) error {
	var (
		req  vo.ProfileReq
		user db.User
	)
	err := c.Bind(&req)
	if err != nil {
		return FailResp(c, ParamError)
	}
	context := c.(CustomContext)
	currentUser := context.CurrentUser()
	if currentUser == nil {
		return FailResp(c, TokenMissing)
	}
	u.base.db.Find(&user, currentUser.Id)
	if req.Password != "" {
		password, err := bcrypt.GenerateFromPassword([]byte(req.Password), 10)
		if err != nil {
			return FailResp(c, Fail)
		}
		user.Password = string(password)
	}
	user.Nickname = req.Nickname
	user.AvatarUrl = req.AvatarUrl
	user.Slogan = req.Slogan
	user.CoverUrl = req.CoverUrl
	user.Email = req.Email

	if err := u.base.db.Save(&user).Error; err != nil {
		return FailResp(c, Fail)
	}
	return SuccessResp(c, h{})
}

// ---------- 管理员用户管理 ----------

type adminUserItem struct {
	Id        int32      `json:"id"`
	Username  string     `json:"username"`
	Nickname  string     `json:"nickname"`
	Role      string     `json:"role"`
	CreatedAt *time.Time `json:"createdAt,omitempty"`
	MemoCount int64      `json:"memoCount"`
}

// AdminListUsers 管理员查看全部用户。不返回密码哈希。
func (u UserHandler) AdminListUsers(c echo.Context) error {
	ctx := c.(CustomContext)
	if !ctx.IsAdmin() {
		return FailRespWithMsg(c, Fail, "没有权限")
	}
	var users []db.User
	if err := u.base.db.Order("id asc").Find(&users).Error; err != nil {
		return FailRespWithMsg(c, Fail, "查询失败")
	}
	list := make([]adminUserItem, 0, len(users))
	for _, x := range users {
		var cnt int64
		u.base.db.Table("Memo").Where("userId = ?", x.Id).Count(&cnt)
		list = append(list, adminUserItem{
			Id:        x.Id,
			Username:  x.Username,
			Nickname:  x.Nickname,
			Role:      x.Role,
			CreatedAt: x.CreatedAt,
			MemoCount: cnt,
		})
	}
	return SuccessResp(c, list)
}

// AdminUpdateUser 管理员重置指定用户的密码 / 修改角色 / 修改昵称。
// 禁止管理员修改自己的角色，避免把系统里的唯一管理员降级后失去管理入口。
func (u UserHandler) AdminUpdateUser(c echo.Context) error {
	ctx := c.(CustomContext)
	if !ctx.IsAdmin() {
		return FailRespWithMsg(c, Fail, "没有权限")
	}
	var req struct {
		Id       int32  `json:"id"`
		Password string `json:"password"`
		Nickname string `json:"nickname"`
		Role     string `json:"role"`
	}
	if err := c.Bind(&req); err != nil {
		return FailResp(c, ParamError)
	}
	if req.Id <= 0 {
		return FailRespWithMsg(c, Fail, "用户ID不能为空")
	}
	var user db.User
	if err := u.base.db.First(&user, req.Id).Error; err != nil {
		return FailRespWithMsg(c, Fail, "用户不存在")
	}
	if user.Id == ctx.CurrentUser().Id && req.Role != "" && req.Role != user.Role {
		return FailRespWithMsg(c, Fail, "不能修改自己的角色")
	}
	if req.Role != "" {
		if req.Role != "admin" && req.Role != "user" && req.Role != "readonly" {
			return FailRespWithMsg(c, Fail, "角色只能是 admin / user / readonly")
		}
		user.Role = req.Role
	}
	if req.Nickname != "" {
		user.Nickname = req.Nickname
	}
	if req.Password != "" {
		if len(req.Password) < 6 {
			return FailRespWithMsg(c, Fail, "密码至少 6 位")
		}
		hashed, err := bcrypt.GenerateFromPassword([]byte(req.Password), 10)
		if err != nil {
			return FailRespWithMsg(c, Fail, "密码加密失败")
		}
		user.Password = string(hashed)
	}
	now := time.Now()
	user.UpdatedAt = &now
	if err := u.base.db.Save(&user).Error; err != nil {
		u.base.log.Error().Msgf("管理员修改用户失败:%s", err)
		return FailRespWithMsg(c, Fail, "保存失败")
	}
	return SuccessResp(c, h{})
}

// AdminDeleteUser 管理员删除用户。
// 始终清理该用户的评论与点赞记录；deleteContent=true 时连同其发布的 memo 一并删除。
func (u UserHandler) AdminDeleteUser(c echo.Context) error {
	ctx := c.(CustomContext)
	if !ctx.IsAdmin() {
		return FailRespWithMsg(c, Fail, "没有权限")
	}
	var req struct {
		Id            int32 `json:"id"`
		DeleteContent bool  `json:"deleteContent"`
	}
	if err := c.Bind(&req); err != nil {
		return FailResp(c, ParamError)
	}
	if req.Id <= 0 {
		return FailRespWithMsg(c, Fail, "用户ID不能为空")
	}
	if req.Id == ctx.CurrentUser().Id {
		return FailRespWithMsg(c, Fail, "不能删除自己")
	}
	var user db.User
	if err := u.base.db.First(&user, req.Id).Error; err != nil {
		return FailRespWithMsg(c, Fail, "用户不存在")
	}

	tx := u.base.db.Begin()
	if tx.Error != nil {
		return FailRespWithMsg(c, Fail, "事务开启失败")
	}
	fail := func(msg string, err error) error {
		tx.Rollback()
		u.base.log.Error().Msgf("%s:%v", msg, err)
		return FailRespWithMsg(c, Fail, msg)
	}

	// 该用户发表过的评论（Comment.author 存的是用户ID字符串）
	if err := tx.Exec("DELETE FROM Comment WHERE author = ?", strconv.Itoa(int(req.Id))).Error; err != nil {
		return fail("清理用户评论失败", err)
	}
	// 该用户点过的赞
	if err := tx.Exec("DELETE FROM MemoLike WHERE userId = ?", req.Id).Error; err != nil {
		return fail("清理用户点赞失败", err)
	}
	if req.DeleteContent {
		if err := tx.Exec("DELETE FROM Comment WHERE memoId IN (SELECT id FROM Memo WHERE userId = ?)", req.Id).Error; err != nil {
			return fail("清理朋友圈评论失败", err)
		}
		if err := tx.Exec("DELETE FROM MemoLike WHERE memoId IN (SELECT id FROM Memo WHERE userId = ?)", req.Id).Error; err != nil {
			return fail("清理朋友圈点赞失败", err)
		}
		if err := tx.Exec("DELETE FROM Memo WHERE userId = ?", req.Id).Error; err != nil {
			return fail("清理朋友圈失败", err)
		}
	}
	if err := tx.Delete(&db.User{}, req.Id).Error; err != nil {
		return fail("删除用户失败", err)
	}
	if err := tx.Commit().Error; err != nil {
		return FailRespWithMsg(c, Fail, "提交事务失败")
	}
	return SuccessResp(c, h{})
}
