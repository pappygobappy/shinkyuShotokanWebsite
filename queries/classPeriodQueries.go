package queries

import (
	"log"
	"shinkyuShotokan/initializers"
	"shinkyuShotokan/models"
)

func GetClassPeriodById(id string) models.ClassPeriod {
	var classPeriod models.ClassPeriod
	result := initializers.DB.Where("id = ?", id).First(&classPeriod)
	if result.Error != nil {
		log.Print(result.Error)
	}
	return classPeriod
}
