package queries

import (
	"log"
	"time"

	"shinkyuShotokan/initializers"
	"shinkyuShotokan/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

func GetUsers() []models.User {
	var users []models.User
	result := initializers.DB.Find(&users)
	if result.Error != nil {
		log.Print(result.Error)
	}
	return users
}

func GetUserById(id uint) models.User {
	var user models.User
	result := initializers.DB.Where("id = ?", id).First(&user)
	if result.Error != nil {
		log.Print(result.Error)
	}
	return user
}

func GetUserByEmail(email string) models.User {
	var user models.User
	result := initializers.DB.Where("email = ?", email).First(&user)
	if result.Error != nil {
		log.Print(result.Error)
	}
	return user
}

// CreatePasswordResetToken deletes the user's outstanding reset tokens and
// creates a new one valid for one hour. Email delivery is not this layer's
// job; callers decide what to do with the returned token.
func CreatePasswordResetToken(userID uint) (models.PasswordResetToken, error) {
	initializers.DB.Where("user_id = ?", userID).Delete(&models.PasswordResetToken{})
	reset := models.PasswordResetToken{
		UserID:    userID,
		Token:     uuid.NewString(),
		ExpiresAt: time.Now().Add(time.Hour),
	}
	if err := initializers.DB.Create(&reset).Error; err != nil {
		return models.PasswordResetToken{}, err
	}
	return reset, nil
}

func GetPasswordResetToken(token string) models.PasswordResetToken {
	var reset models.PasswordResetToken
	initializers.DB.Where("token = ?", token).First(&reset)
	return reset
}

// CompletePasswordReset atomically sets the user's new password hash, marks
// the reset token used, and removes the user's other outstanding tokens so
// the single-use guarantee holds even if one statement fails.
func CompletePasswordReset(userID uint, token, hash string) error {
	return initializers.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.User{}).
			Where("id = ?", userID).
			Update("password_hash", hash).Error; err != nil {
			return err
		}

		if err := tx.Model(&models.PasswordResetToken{}).
			Where("token = ?", token).
			Update("used_at", time.Now()).Error; err != nil {
			return err
		}

		return tx.Where("user_id = ? AND token <> ?", userID, token).
			Delete(&models.PasswordResetToken{}).Error
	})
}
